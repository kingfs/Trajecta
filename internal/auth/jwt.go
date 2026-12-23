package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

const (
	MonitorJWTIssuer   = "trajecta-monitor"
	MonitorJWTAudience = "trajecta-monitor-ui"

	defaultSessionTTL         = 24 * time.Hour
	defaultSessionMaxLifetime = 7 * 24 * time.Hour
	// A rolling session is re-signed at most once per five minutes (or a
	// quarter of a shorter idle TTL). Re-signing on every dashboard read would
	// add a Set-Cookie to each parallel request for no security benefit; waiting
	// longer than the shorter of those two windows would leave an active token
	// close enough to expiry that the configured idle lifetime is misleading.
	maxSessionRenewInterval = 5 * time.Minute
)

var (
	ErrJWTSecretTooShort = errors.New("jwt secret must be at least 32 bytes")
	ErrInvalidJWT        = errors.New("invalid jwt")
)

type JWTManager struct {
	secret      []byte
	issuer      string
	audience    string
	ttl         time.Duration
	maxLifetime time.Duration
	now         func() time.Time
}

type JWTOptions struct {
	Secret   []byte
	Issuer   string
	Audience string
	TTL      time.Duration
	// MaxLifetime caps the whole login regardless of activity. Zero uses the
	// seven-day Monitor default. The initial and every renewed token expire at
	// min(now + TTL, session start + MaxLifetime), so a smaller maximum is
	// enforced for the first token too.
	MaxLifetime time.Duration
	Now         func() time.Time
}

type jwtHeader struct {
	Algorithm string `json:"alg"`
	Type      string `json:"typ"`
}

type jwtClaims struct {
	Issuer    string `json:"iss"`
	Subject   string `json:"sub"`
	Audience  string `json:"aud"`
	Expires   int64  `json:"exp"`
	NotBefore int64  `json:"nbf"`
	IssuedAt  int64  `json:"iat"`
	JWTID     string `json:"jti"`
	UserID    int    `json:"uid"`
	Username  string `json:"username"`
	Role      string `json:"role"`
	Scope     string `json:"scope"`
	// SessionFingerprint ties the token to the password hash that was current
	// when it was issued; SessionVerifier checks it on every Monitor request.
	SessionFingerprint string `json:"pwd,omitempty"`
	// SessionStartedAt survives every rolling renewal; SessionExpiresAt is the
	// absolute deadline set at login. Both are Unix seconds like exp/iat.
	SessionStartedAt int64 `json:"session_started_at,omitempty"`
	SessionExpiresAt int64 `json:"session_expires_at,omitempty"`
}

func NewJWTManager(opts JWTOptions) (*JWTManager, error) {
	if len(opts.Secret) < 32 {
		return nil, ErrJWTSecretTooShort
	}
	issuer := strings.TrimSpace(opts.Issuer)
	if issuer == "" {
		issuer = MonitorJWTIssuer
	}
	audience := strings.TrimSpace(opts.Audience)
	if audience == "" {
		audience = MonitorJWTAudience
	}
	ttl := opts.TTL
	if ttl <= 0 {
		ttl = defaultSessionTTL
	}
	maxLifetime := opts.MaxLifetime
	if maxLifetime <= 0 {
		maxLifetime = defaultSessionMaxLifetime
	}
	now := opts.Now
	if now == nil {
		now = func() time.Time { return time.Now().UTC() }
	}
	secret := make([]byte, len(opts.Secret))
	copy(secret, opts.Secret)
	return &JWTManager{secret: secret, issuer: issuer, audience: audience, ttl: ttl, maxLifetime: maxLifetime, now: now}, nil
}

func NewEphemeralJWTManager(ttl time.Duration) (*JWTManager, error) {
	var secret [32]byte
	if _, err := rand.Read(secret[:]); err != nil {
		return nil, err
	}
	// An ephemeral process cannot promise a rolling session beyond its own
	// lifetime; keeping the old fixed-TTL behaviour is the honest contract.
	if ttl <= 0 {
		ttl = defaultSessionTTL
	}
	return NewJWTManager(JWTOptions{Secret: secret[:], TTL: ttl, MaxLifetime: ttl})
}

func (m *JWTManager) IssueToken(principal Principal) (TokenResult, error) {
	if m == nil {
		return TokenResult{}, errors.New("jwt manager not configured")
	}
	if principal.UserID <= 0 || strings.TrimSpace(principal.Username) == "" {
		return TokenResult{}, errors.New("jwt principal is incomplete")
	}
	now := m.now().UTC()
	expires := now.Add(m.ttl)
	sessionExpires := now.Add(m.maxLifetime)
	if sessionExpires.Before(expires) {
		expires = sessionExpires
	}
	claims := jwtClaims{
		Issuer:             m.issuer,
		Subject:            strconv.Itoa(principal.UserID),
		Audience:           m.audience,
		Expires:            expires.Unix(),
		NotBefore:          now.Add(-30 * time.Second).Unix(),
		IssuedAt:           now.Unix(),
		UserID:             principal.UserID,
		Username:           principal.Username,
		Role:               principal.Role,
		Scope:              principal.Scope,
		SessionFingerprint: principal.SessionFingerprint,
		SessionStartedAt:   now.Unix(),
		SessionExpiresAt:   sessionExpires.Unix(),
	}
	return m.issueClaims(claims)
}

// RenewToken slides an authenticated session within its original absolute
// deadline. principal must be the verified copy returned by
// JWTManager.VerifyToken (SessionVerifier additionally checks its account and
// password binding before calling this method). On a successful renewal the
// pointer's token timing fields are updated to the new token; the caller
// publishes it to the browser as the same session cookie.
func (m *JWTManager) RenewToken(principal *Principal) (TokenResult, bool, error) {
	if m == nil || principal == nil || principal.UserID <= 0 || strings.TrimSpace(principal.Username) == "" {
		return TokenResult{}, false, errors.New("jwt session is incomplete")
	}
	if principal.SessionStartedAt.IsZero() || principal.SessionExpiresAt.IsZero() || principal.TokenIssuedAt.IsZero() || principal.TokenExpiresAt.IsZero() {
		return TokenResult{}, false, nil
	}
	now := m.now().UTC()
	interval := m.renewInterval()
	if interval <= 0 || now.Before(principal.TokenIssuedAt.Add(interval)) {
		return TokenResult{}, false, nil
	}
	if !now.Before(principal.SessionExpiresAt) {
		return TokenResult{}, false, nil
	}
	expires := now.Add(m.ttl)
	if expires.After(principal.SessionExpiresAt) {
		expires = principal.SessionExpiresAt
	}
	// Near the absolute ceiling there is no later expiry to hand out. Returning
	// the same token would only create Set-Cookie churn on every request.
	if !expires.After(now) || !expires.After(principal.TokenExpiresAt) {
		return TokenResult{}, false, nil
	}
	claims := jwtClaims{
		Issuer:             m.issuer,
		Subject:            strconv.Itoa(principal.UserID),
		Audience:           m.audience,
		Expires:            expires.Unix(),
		NotBefore:          now.Add(-30 * time.Second).Unix(),
		IssuedAt:           now.Unix(),
		UserID:             principal.UserID,
		Username:           principal.Username,
		Role:               principal.Role,
		Scope:              principal.Scope,
		SessionFingerprint: principal.SessionFingerprint,
		SessionStartedAt:   principal.SessionStartedAt.Unix(),
		SessionExpiresAt:   principal.SessionExpiresAt.Unix(),
	}
	token, err := m.issueClaims(claims)
	if err != nil {
		return TokenResult{}, false, err
	}
	principal.TokenIssuedAt = now
	principal.TokenExpiresAt = expires
	principal.RenewAt = now.Add(interval)
	return token, true, nil
}

func (m *JWTManager) issueClaims(claims jwtClaims) (TokenResult, error) {
	jti, err := randomJWTID()
	if err != nil {
		return TokenResult{}, err
	}
	claims.JWTID = jti
	token, err := m.sign(jwtHeader{Algorithm: "HS256", Type: "JWT"}, claims)
	if err != nil {
		return TokenResult{}, err
	}
	return TokenResult{Token: token, Prefix: tokenDisplayPrefix(token)}, nil
}

func (m *JWTManager) renewInterval() time.Duration {
	if m == nil || m.ttl <= 0 {
		return 0
	}
	interval := m.ttl / 4
	if interval > maxSessionRenewInterval {
		interval = maxSessionRenewInterval
	}
	return interval
}

func (m *JWTManager) VerifyToken(ctx context.Context, token string) (Principal, bool, error) {
	_ = ctx
	if m == nil {
		return Principal{}, false, nil
	}
	claims, err := m.verify(strings.TrimSpace(token))
	if errors.Is(err, ErrInvalidJWT) {
		return Principal{}, false, nil
	}
	if err != nil {
		return Principal{}, false, err
	}
	startedAt := time.Unix(claims.SessionStartedAt, 0).UTC()
	sessionExpires := time.Unix(claims.SessionExpiresAt, 0).UTC()
	issuedAt := time.Unix(claims.IssuedAt, 0).UTC()
	expiresAt := time.Unix(claims.Expires, 0).UTC()
	// A token from before rolling sessions has no session claims. It remains
	// valid only until its original exp and can never be renewed.
	if claims.SessionStartedAt <= 0 || claims.SessionExpiresAt <= 0 {
		startedAt = issuedAt
		sessionExpires = expiresAt
	}
	return Principal{
		UserID:             claims.UserID,
		Username:           claims.Username,
		Role:               claims.Role,
		Scope:              claims.Scope,
		SessionFingerprint: claims.SessionFingerprint,
		SessionStartedAt:   startedAt,
		SessionExpiresAt:   sessionExpires,
		TokenIssuedAt:      issuedAt,
		TokenExpiresAt:     expiresAt,
		RenewAt:            issuedAt.Add(m.renewInterval()),
	}, true, nil
}

func (m *JWTManager) sign(header jwtHeader, claims jwtClaims) (string, error) {
	headerJSON, err := json.Marshal(header)
	if err != nil {
		return "", err
	}
	claimsJSON, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	unsigned := base64.RawURLEncoding.EncodeToString(headerJSON) + "." + base64.RawURLEncoding.EncodeToString(claimsJSON)
	mac := hmac.New(sha256.New, m.secret)
	_, _ = mac.Write([]byte(unsigned))
	signature := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return unsigned + "." + signature, nil
}

func (m *JWTManager) verify(token string) (jwtClaims, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 || parts[0] == "" || parts[1] == "" || parts[2] == "" {
		return jwtClaims{}, ErrInvalidJWT
	}
	var header jwtHeader
	if err := decodeJWTPart(parts[0], &header); err != nil {
		return jwtClaims{}, ErrInvalidJWT
	}
	if header.Algorithm != "HS256" || header.Type != "JWT" {
		return jwtClaims{}, ErrInvalidJWT
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return jwtClaims{}, ErrInvalidJWT
	}
	unsigned := parts[0] + "." + parts[1]
	mac := hmac.New(sha256.New, m.secret)
	_, _ = mac.Write([]byte(unsigned))
	if !hmac.Equal(signature, mac.Sum(nil)) {
		return jwtClaims{}, ErrInvalidJWT
	}
	var claims jwtClaims
	if err := decodeJWTPart(parts[1], &claims); err != nil {
		return jwtClaims{}, ErrInvalidJWT
	}
	now := m.now().UTC().Unix()
	if claims.Issuer != m.issuer || claims.Audience != m.audience {
		return jwtClaims{}, ErrInvalidJWT
	}
	if claims.UserID <= 0 || strings.TrimSpace(claims.Username) == "" || claims.Subject != strconv.Itoa(claims.UserID) {
		return jwtClaims{}, ErrInvalidJWT
	}
	if claims.Expires <= now || claims.NotBefore > now+30 || claims.IssuedAt > now+30 {
		return jwtClaims{}, ErrInvalidJWT
	}
	if claims.SessionStartedAt > 0 || claims.SessionExpiresAt > 0 {
		if claims.SessionStartedAt <= 0 || claims.SessionExpiresAt <= 0 {
			return jwtClaims{}, ErrInvalidJWT
		}
		if claims.SessionStartedAt > claims.IssuedAt+30 || claims.SessionExpiresAt < claims.Expires || claims.SessionExpiresAt < claims.SessionStartedAt {
			return jwtClaims{}, ErrInvalidJWT
		}
	}
	return claims, nil
}

func decodeJWTPart(part string, dst any) error {
	raw, err := base64.RawURLEncoding.DecodeString(part)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, dst)
}

func randomJWTID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("generate jwt id: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b[:]), nil
}
