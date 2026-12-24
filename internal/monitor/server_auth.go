package monitor

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kingfs/Trajecta/internal/auth"
	"github.com/kingfs/Trajecta/internal/opaudit"
	"github.com/kingfs/Trajecta/internal/platform/httpx"
)

const (
	// loginBodyLimit bounds the one unauthenticated JSON body in the Monitor.
	// A login payload is two short strings; anything larger is an attempt to make
	// the process allocate before it has authenticated anyone.
	loginBodyLimit = 64 << 10
	// loginMaxFailures is per (client IP, username) inside loginFailureWindow.
	// Ten wrong passwords in a quarter of an hour is far above an operator typo
	// and far below a useful online guessing rate.
	loginMaxFailures   = 10
	loginFailureWindow = 15 * time.Minute
	// SameSite is defense in depth, not a substitute for the Origin check or
	// the per-origin name below. There is deliberately no single global session
	// cookie: cookies ignore ports, so two Monitor listeners on the same host
	// would otherwise overwrite one shared slot and receive each other's token.
	monitorSessionCookie = "trajecta_monitor_session"
	// Keep the session off the proxy's /v1 paths and the management MCP
	// endpoint, even on the same hostname.
	monitorSessionCookiePath = "/api"
)

func monitorSessionCookieNameForRequest(r *http.Request) string {
	authority := strings.ToLower(strings.TrimSpace(r.Host))
	if host, port, err := net.SplitHostPort(authority); err == nil {
		host = strings.TrimSuffix(host, ".")
		// Browsers omit the default port in Host; canonicalise an explicit
		// default to the same name so :443 and the bare hostname share one
		// login while every non-default port gets its own.
		if port == "80" || port == "443" {
			authority = host
		} else {
			authority = net.JoinHostPort(host, port)
		}
	} else if strings.HasPrefix(authority, "[") && strings.HasSuffix(authority, "]") {
		authority = strings.TrimSuffix(strings.TrimPrefix(authority, "["), "]")
	} else {
		authority = strings.TrimSuffix(authority, ".")
	}
	sum := sha256.Sum256([]byte("trajecta-monitor-session:" + authority))
	return monitorSessionCookie + "_" + hex.EncodeToString(sum[:8])
}

func setMonitorSessionCookie(w http.ResponseWriter, r *http.Request, value string, maxAge int, secure bool) {
	http.SetCookie(w, &http.Cookie{
		Name:     monitorSessionCookieNameForRequest(r),
		Value:    value,
		Path:     monitorSessionCookiePath,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   secure,
		MaxAge:   maxAge,
	})
}

// clearLegacyMonitorSessionCookies retires the pre-isolation names, including
// the original root-path cookie. It never touches another listener's scoped
// name. New logins can therefore replace their own cookie in one Set-Cookie;
// only an explicit logout also expires the scoped name.
func clearLegacyMonitorSessionCookies(w http.ResponseWriter, secure bool) {
	for _, path := range []string{monitorSessionCookiePath, "/"} {
		http.SetCookie(w, &http.Cookie{
			Name:     monitorSessionCookie,
			Value:    "",
			Path:     path,
			HttpOnly: true,
			SameSite: http.SameSiteLaxMode,
			Secure:   secure,
			MaxAge:   -1,
		})
	}
}

// clearMonitorSessionCookies removes this request authority's cookie plus the
// pre-isolation shared names. Other Monitor listeners on the same host are
// untouched because their per-origin names hash differently.
func clearMonitorSessionCookies(w http.ResponseWriter, r *http.Request, secure bool) {
	setMonitorSessionCookie(w, r, "", -1, secure)
	clearLegacyMonitorSessionCookies(w, secure)
}

func authStatusAPIHandler(verifier auth.TokenVerifier) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if verifier == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"auth_required": true, "error": "monitor authentication is not configured"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"auth_required": true})
	}
}
func authLoginAPIHandler(authStore *auth.Store, jwtManager *auth.JWTManager, ttl time.Duration, secureCookie bool) http.HandlerFunc {
	throttle := newLoginThrottle()
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		if !monitorRequestSameOrigin(r) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "same-origin request required"})
			return
		}
		if authStore == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "auth store not configured"})
			return
		}
		var req loginRequest
		if err := httpx.DecodeJSON(w, r, &req, loginBodyLimit); err != nil {
			writeJSON(w, httpx.StatusForError(err), map[string]string{"error": "invalid login payload"})
			return
		}
		key := loginAttemptKey(r, req.Username)
		if wait := throttle.retryAfter(key); wait > 0 {
			w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds()+0.999)))
			slog.Warn("Monitor login rejected", "reason", "rate_limited", "username", strings.TrimSpace(req.Username), "remote", loginRemoteHost(r))
			writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "too many login attempts; try again later"})
			return
		}
		var token auth.TokenResult
		var err error
		if jwtManager != nil {
			var principal auth.Principal
			principal, err = authStore.AuthenticatePassword(r.Context(), req.Username, req.Password)
			if err == nil {
				token, err = jwtManager.IssueToken(principal)
			}
		} else {
			token, err = authStore.Login(r.Context(), req.Username, req.Password, ttl)
		}
		if err != nil {
			throttle.recordFailure(key)
			// The username is safe to log; the password never is.
			slog.Warn("Monitor login failed", "username", strings.TrimSpace(req.Username), "remote", loginRemoteHost(r))
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid username or password"})
			return
		}
		throttle.reset(key)
		clearLegacyMonitorSessionCookies(w, secureCookie)
		setMonitorSessionCookie(w, r, token.Token, int(ttl.Seconds()), secureCookie)
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}
}

// authLogoutAPIHandler clears the session cookie. It is intentionally
// unauthenticated: an expired or already-cleared cookie must still log out.
func authLogoutAPIHandler(secureCookie bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		if !monitorRequestSameOrigin(r) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "same-origin request required"})
			return
		}
		clearMonitorSessionCookies(w, r, secureCookie)
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}
}

// loginThrottle is an in-memory, per-(IP, username) failure counter. It is not
// a distributed rate limiter; it exists so the only unauthenticated write
// endpoint cannot be used as an online password oracle or as a bcrypt CPU sink.
type loginThrottle struct {
	mu      sync.Mutex
	entries map[string]loginThrottleEntry
	max     int
	window  time.Duration
	maxKeys int
	now     func() time.Time
}

type loginThrottleEntry struct {
	failures     int
	windowStart  time.Time
	blockedUntil time.Time
}

func newLoginThrottle() *loginThrottle {
	return newLoginThrottleWithClock(time.Now)
}

func newLoginThrottleWithClock(now func() time.Time) *loginThrottle {
	if now == nil {
		now = time.Now
	}
	return &loginThrottle{
		entries: make(map[string]loginThrottleEntry),
		max:     loginMaxFailures,
		window:  loginFailureWindow,
		maxKeys: 4096,
		now:     now,
	}
}

func (t *loginThrottle) retryAfter(key string) time.Duration {
	if t == nil {
		return 0
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	entry, ok := t.entries[key]
	if !ok {
		return 0
	}
	now := t.now()
	if entry.blockedUntil.After(now) {
		return entry.blockedUntil.Sub(now)
	}
	if now.Sub(entry.windowStart) > t.window {
		delete(t.entries, key)
	}
	return 0
}

func (t *loginThrottle) recordFailure(key string) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.now()
	entry, ok := t.entries[key]
	if !ok || now.Sub(entry.windowStart) > t.window {
		entry = loginThrottleEntry{windowStart: now}
	}
	entry.failures++
	if entry.failures >= t.max {
		entry.failures = 0
		entry.windowStart = now
		entry.blockedUntil = now.Add(t.window)
	}
	t.entries[key] = entry
	if len(t.entries) > t.maxKeys {
		t.pruneLocked(now)
	}
}

func (t *loginThrottle) reset(key string) {
	if t == nil {
		return
	}
	t.mu.Lock()
	delete(t.entries, key)
	t.mu.Unlock()
}

// pruneLocked drops expired entries. When a flood of distinct keys fills the
// map it evicts the oldest unblocked entries first and never clears an active
// block: wiping the map reset every real block, and the username half of the key
// is attacker-chosen, so 4097 distinct usernames used to defeat the throttle.
func (t *loginThrottle) pruneLocked(now time.Time) {
	for key, entry := range t.entries {
		if entry.blockedUntil.After(now) {
			continue
		}
		if now.Sub(entry.windowStart) > t.window {
			delete(t.entries, key)
		}
	}
	if len(t.entries) <= t.maxKeys {
		return
	}
	type victim struct {
		key   string
		start time.Time
	}
	victims := make([]victim, 0, len(t.entries))
	for key, entry := range t.entries {
		if entry.blockedUntil.After(now) {
			continue
		}
		victims = append(victims, victim{key: key, start: entry.windowStart})
	}
	sort.Slice(victims, func(i, j int) bool { return victims[i].start.Before(victims[j].start) })
	for _, candidate := range victims {
		if len(t.entries) <= t.maxKeys {
			return
		}
		delete(t.entries, candidate.key)
	}
	// Only active blocks remain. Keep the newest maxKeys of them; an attacker
	// cannot manufacture these without first failing real logins.
	if len(t.entries) > t.maxKeys {
		blocked := make([]victim, 0, len(t.entries))
		for key, entry := range t.entries {
			blocked = append(blocked, victim{key: key, start: entry.windowStart})
		}
		sort.Slice(blocked, func(i, j int) bool { return blocked[i].start.Before(blocked[j].start) })
		for _, candidate := range blocked {
			if len(t.entries) <= t.maxKeys {
				return
			}
			delete(t.entries, candidate.key)
		}
	}
}

func loginAttemptKey(r *http.Request, username string) string {
	return loginRemoteHost(r) + "|" + strings.ToLower(strings.TrimSpace(username))
}

func loginRemoteHost(r *http.Request) string {
	if r == nil {
		return ""
	}
	host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	if err != nil {
		return strings.TrimSpace(r.RemoteAddr)
	}
	return host
}

// healthAPIHandler is the only side-effect-free, data-free endpoint the Monitor
// exposes without a credential. It exists so a load balancer or container
// runtime can probe liveness without holding an operator token.
func healthAPIHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		if r.Method != http.MethodHead {
			_, _ = w.Write([]byte(`{"status":"ok"}`))
		}
	}
}
func authCheckAPIHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}
}
func authMeAPIHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		principal, ok := auth.PrincipalFromContext(r.Context())
		if !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		writeJSON(w, http.StatusOK, meResponse{
			Username: principal.Username,
			Role:     principal.Role,
			Scope:    principal.Scope,
		})
	}
}
func authChangePasswordAPIHandler(authStore *auth.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		if authStore == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "auth store not configured"})
			return
		}
		principal, ok := auth.PrincipalFromContext(r.Context())
		if !ok || strings.TrimSpace(principal.Username) == "" {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		var req changePasswordRequest
		if err := httpx.DecodeJSON(w, r, &req, httpx.DefaultMaxBodyBytes); err != nil {
			writeJSON(w, httpx.StatusForError(err), map[string]string{"error": "invalid password payload"})
			return
		}
		if err := authStore.VerifyPassword(r.Context(), principal.Username, req.CurrentPassword); err != nil {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "current password is incorrect"})
			return
		}
		if err := authStore.ResetPassword(r.Context(), principal.Username, req.NewPassword); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}
}
func authTokensAPIHandler(authStore *auth.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if rejectStructuralNonCanonicalWritePath(w, r) {
			return
		}
		switch r.Method {
		case http.MethodGet:
			handleListAuthTokens(w, r, authStore)
		case http.MethodPost:
			handleCreateAuthToken(w, r, authStore)
		default:
			http.NotFound(w, r)
		}
	}
}
func handleListAuthTokens(w http.ResponseWriter, r *http.Request, authStore *auth.Store) {
	if authStore == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "auth store not configured"})
		return
	}
	principal, ok := auth.PrincipalFromContext(r.Context())
	if !ok || strings.TrimSpace(principal.Username) == "" {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	tokens, err := authStore.ListTokens(r.Context(), principal.Username)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	items := make([]tokenItem, 0, len(tokens))
	for _, token := range tokens {
		items = append(items, tokenItemFromRecord(token))
	}
	writeJSON(w, http.StatusOK, tokenListResponse{
		Items: items,
		Total: len(items),
	})
}
func handleCreateAuthToken(w http.ResponseWriter, r *http.Request, authStore *auth.Store) {
	if authStore == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "auth store not configured"})
		return
	}
	principal, ok := auth.PrincipalFromContext(r.Context())
	if !ok || strings.TrimSpace(principal.Username) == "" {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	var req createTokenRequest
	if err := httpx.DecodeJSON(w, r, &req, httpx.DefaultMaxBodyBytes); err != nil {
		writeJSON(w, httpx.StatusForError(err), map[string]string{"error": "invalid token payload"})
		return
	}
	var ttl time.Duration
	if strings.TrimSpace(req.TTL) != "" {
		parsed, err := time.ParseDuration(req.TTL)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid ttl"})
			return
		}
		ttl = parsed
	}
	token, err := authStore.CreateTokenWithOptions(r.Context(), principal.Username, req.Name, auth.TokenOptions{
		Scope:         req.Scope,
		TTL:           ttl,
		AllowedModels: req.AllowedModels,
		RPMLimit:      req.RPMLimit,
	})
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	allowedModels := token.AllowedModels
	if allowedModels == nil {
		allowedModels = []string{}
	}
	writeJSON(w, http.StatusOK, createTokenResponse{
		Token:         token.Token,
		Prefix:        token.Prefix,
		AllowedModels: allowedModels,
		RPMLimit:      token.RPMLimit,
	})
}
func authTokenDetailAPIHandler(authStore *auth.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if rejectStructuralNonCanonicalWritePath(w, r) {
			return
		}
		if r.Method != http.MethodDelete {
			http.NotFound(w, r)
			return
		}
		if authStore == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "auth store not configured"})
			return
		}
		principal, ok := auth.PrincipalFromContext(r.Context())
		if !ok || strings.TrimSpace(principal.Username) == "" {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		tokenIDText := strings.TrimPrefix(pathClean(r.URL.Path), "/api/auth/tokens/")
		tokenID, err := strconv.Atoi(tokenIDText)
		if err != nil || tokenID <= 0 {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "token not found"})
			return
		}
		deleteToken := parseBool(r.URL.Query().Get("delete"))
		if deleteToken {
			err = authStore.DeleteToken(r.Context(), principal.Username, tokenID)
		} else {
			err = authStore.RevokeToken(r.Context(), principal.Username, tokenID)
		}
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				writeJSON(w, http.StatusNotFound, map[string]string{"error": "token not found"})
				return
			}
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}
}

// monitorSessionAuth carries monitor-specific cookie settings beside the
// verifier. RegisterRoutes wraps its verifier once, so the ordinary and admin
// auth gates share the same rolling-session policy without changing every
// route's call signature.
type monitorSessionAuth struct {
	verifier     auth.TokenVerifier
	secureCookie bool
}

func (v *monitorSessionAuth) VerifyToken(ctx context.Context, token string) (auth.Principal, bool, error) {
	if v == nil || v.verifier == nil {
		return auth.Principal{}, false, nil
	}
	return v.verifier.VerifyToken(ctx, token)
}

func (v *monitorSessionAuth) VerifySessionToken(ctx context.Context, token string) (auth.Principal, auth.TokenResult, bool, error) {
	if v == nil || v.verifier == nil {
		return auth.Principal{}, auth.TokenResult{}, false, nil
	}
	if rolling, ok := v.verifier.(auth.SessionTokenVerifier); ok {
		return rolling.VerifySessionToken(ctx, token)
	}
	principal, ok, err := v.verifier.VerifyToken(ctx, token)
	return principal, auth.TokenResult{}, ok, err
}

func monitorSecureSessionCookie(verifier auth.TokenVerifier) bool {
	policy, ok := verifier.(*monitorSessionAuth)
	return ok && policy.secureCookie
}

func writeMonitorAuthUnavailable(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusServiceUnavailable, map[string]string{
		"code":  "auth_unavailable",
		"error": "authentication service is temporarily unavailable",
	})
}

func monitorAuthRequired(next http.HandlerFunc, verifier auth.TokenVerifier) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// Internal in-process callers (MCP tools) pass the authenticated
		// principal in the request context only when no verifier is configured.
		// A configured verifier always validates the request credentials.
		principal, ok := auth.PrincipalFromContext(r.Context())
		if verifier != nil || !ok {
			if verifier == nil {
				writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "monitor authentication is not configured"})
				return
			}
			authReq := r
			cookieValue := ""
			if cookie, cookieErr := r.Cookie(monitorSessionCookieNameForRequest(r)); cookieErr == nil && strings.TrimSpace(cookie.Value) != "" && r.Header.Get("Authorization") == "" {
				if (r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions || pathClean(r.URL.Path) == realtimeSocketPath) && !monitorRequestSameOrigin(r) {
					writeJSON(w, http.StatusForbidden, map[string]string{"error": "same-origin request required"})
					return
				}
				cookieValue = cookie.Value
				authReq = r.Clone(r.Context())
				authReq.Header = r.Header.Clone()
				authReq.Header.Set("Authorization", "Bearer "+cookie.Value)
			}
			if cookieValue != "" {
				if sessionVerifier, valid := verifier.(auth.SessionTokenVerifier); valid {
					var renewed auth.TokenResult
					var verifyErr error
					principal, renewed, ok, verifyErr = sessionVerifier.VerifySessionToken(r.Context(), cookieValue)
					if verifyErr != nil {
						// A database or verifier outage is not proof that the
						// browser session ended. Keep 5xx distinct from 401 so
						// clients do not erase a still-valid signed-in state.
						writeMonitorAuthUnavailable(w)
						return
					}
					if ok && renewed.Token != "" {
						// The cookie lifetime mirrors the lifetime the signed
						// replacement actually carries, not a fresh full TTL: near
						// the absolute deadline the token is deliberately shorter.
						cookieTTL := int(principal.TokenExpiresAt.Sub(principal.TokenIssuedAt) / time.Second)
						if cookieTTL < 1 {
							cookieTTL = 1
						}
						setMonitorSessionCookie(w, r, renewed.Token, cookieTTL, monitorSecureSessionCookie(verifier))
					}
				} else {
					principal, ok = auth.VerifyRequest(authReq, verifier)
				}
			} else {
				principal, ok = auth.VerifyRequest(authReq, verifier)
			}
			if !ok {
				w.Header().Set("Cache-Control", "no-store")
				w.Header().Set("WWW-Authenticate", `Bearer realm="trajecta-monitor"`)
				writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
				return
			}
		}
		// The operation-audit middleware sits outside this auth gate, so it
		// cannot see a request's principal directly. Publish the verified actor
		// into the shared request state before handlers run: 401/403 attempts
		// and atomic configuration audits attribute themselves from here.
		opaudit.SetActor(r.Context(), principal.UserID, principal.Username, principal.Role)
		next(w, r.WithContext(auth.WithPrincipal(r.Context(), principal)))
	}
}

// monitorAdminRequired gates a handler behind the verified principal's admin
// role. It composes monitorAuthRequired, so an unauthenticated caller gets the
// same 401 (with the same WWW-Authenticate header) as every other Monitor API
// and only an authenticated non-admin gets 403.
//
// With no verifier configured there is no identity to check, so the request is
// rejected by monitorAuthRequired with 503 before this gate runs. Tests that
// intentionally skip authentication pass auth.AllowAnonymousForTest.
func monitorAdminRequired(next http.HandlerFunc, verifier auth.TokenVerifier) http.HandlerFunc {
	gated := func(w http.ResponseWriter, r *http.Request) {
		principal, ok := auth.PrincipalFromContext(r.Context())
		if !ok || !strings.EqualFold(strings.TrimSpace(principal.Role), "admin") {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "admin role required"})
			return
		}
		next(w, r)
	}
	return monitorAuthRequired(gated, verifier)
}
