package monitor

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/auth"
)

func monitorOriginRequest(method, origin, path string) *http.Request {
	return httptest.NewRequest(method, origin+path, nil)
}

func TestMonitorSessionCookieNameIsScopedByExternalAuthority(t *testing.T) {
	t.Parallel()

	prod := monitorOriginRequest(http.MethodGet, "https://10.2.68.223", "/api/auth/check")
	dev := monitorOriginRequest(http.MethodGet, "https://10.2.68.223:28443", "/api/auth/check")
	if got, want := monitorSessionCookieNameForRequest(prod), monitorSessionCookieNameForRequest(dev); got == want {
		t.Fatalf("same-host listeners on different ports share cookie name %q", got)
	}
	for _, req := range []*http.Request{prod, dev} {
		name := monitorSessionCookieNameForRequest(req)
		if !strings.HasPrefix(name, monitorSessionCookie+"_") || strings.ContainsAny(name, ":=/[]") {
			t.Fatalf("cookie name %q is not a scoped RFC 6265 token", name)
		}
	}

	// Browsers omit default ports; an explicit :443 is the same cookie scope and
	// must not create a second login slot.
	explicitTLS := monitorOriginRequest(http.MethodGet, "https://monitor.example.test:443", "/api/auth/check")
	implicitTLS := monitorOriginRequest(http.MethodGet, "https://monitor.example.test", "/api/auth/check")
	if got, want := monitorSessionCookieNameForRequest(explicitTLS), monitorSessionCookieNameForRequest(implicitTLS); got != want {
		t.Fatalf("explicit default port cookie name = %q, implicit = %q", got, want)
	}
	ipv6Default := monitorOriginRequest(http.MethodGet, "https://[::1]:443", "/api/auth/check")
	ipv6Implicit := monitorOriginRequest(http.MethodGet, "https://[::1]", "/api/auth/check")
	if got, want := monitorSessionCookieNameForRequest(ipv6Default), monitorSessionCookieNameForRequest(ipv6Implicit); got != want {
		t.Fatalf("IPv6 default port cookie name = %q, implicit = %q", got, want)
	}
}

func TestMonitorRejectsSiblingOriginCookieEvenWithTheSameTokenVerifier(t *testing.T) {
	t.Parallel()

	const (
		prodOrigin = "https://10.2.68.223"
		devOrigin  = "https://10.2.68.223:28443"
	)
	handler := monitorAuthRequired(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}, staticTokenVerifier{})

	issuedForProd := monitorOriginRequest(http.MethodGet, prodOrigin, "/api/auth/check")
	cookie := &http.Cookie{Name: monitorSessionCookieNameForRequest(issuedForProd), Value: "good", Path: monitorSessionCookiePath}
	devRequest := monitorOriginRequest(http.MethodGet, devOrigin, "/api/auth/check")
	devRequest.AddCookie(cookie)
	rec := httptest.NewRecorder()
	handler(rec, devRequest)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("prod cookie on dev listener status = %d, want 401", rec.Code)
	}

	ownCookie := &http.Cookie{Name: monitorSessionCookieNameForRequest(devRequest), Value: "good", Path: monitorSessionCookiePath}
	devRequest = monitorOriginRequest(http.MethodGet, devOrigin, "/api/auth/check")
	devRequest.AddCookie(ownCookie)
	rec = httptest.NewRecorder()
	handler(rec, devRequest)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("dev listener with its own cookie status = %d, want 204", rec.Code)
	}
}

func TestCookieJarKeepsBothPortsButServerSelectsOnlyItsOwnName(t *testing.T) {
	t.Parallel()

	// RFC 6265 cookie scope is host+path, not port: a browser will send both
	// same-host cookies to both listeners. The scoped names below keep the
	// application from confusing them; true token confidentiality between
	// unrelated ports still needs distinct hostnames or network isolation.
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	prod, _ := url.Parse("https://10.2.68.223/api/auth/check")
	dev, _ := url.Parse("https://10.2.68.223:28443/api/auth/check")
	prodName := monitorSessionCookieNameForRequest(&http.Request{Host: prod.Host})
	devName := monitorSessionCookieNameForRequest(&http.Request{Host: dev.Host})
	jar.SetCookies(prod, []*http.Cookie{{Name: prodName, Value: "prod-token", Path: "/api"}})
	jar.SetCookies(dev, []*http.Cookie{{Name: devName, Value: "dev-token", Path: "/api"}})

	for name, origin := range map[string]*url.URL{"prod": prod, "dev": dev} {
		cookies := jar.Cookies(origin)
		if len(cookies) != 2 || cookies[0].Name == cookies[1].Name {
			t.Fatalf("jar for %s = %v, want two distinct same-host session cookies", name, cookies)
		}
	}

	// Logout for one authority clears its own name and the old global names,
	// never the sibling authority's scoped name.
	req := monitorOriginRequest(http.MethodPost, "https://10.2.68.223:28443", "/api/auth/logout")
	rec := httptest.NewRecorder()
	authLogoutAPIHandler(true)(rec, req)
	for _, cleared := range rec.Result().Cookies() {
		if cleared.Name == prodName {
			t.Fatalf("dev logout cleared sibling cookie %q", cleared.Name)
		}
	}
}

func TestMonitorLoginAndRenewalPublishOnlyTheRequestOriginsCookie(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "control.sqlite3")
	if err := auth.MigrateDatabaseUp("sqlite", dbPath, 0); err != nil {
		t.Fatalf("auth.MigrateDatabaseUp() error = %v", err)
	}
	authStore, err := auth.OpenDatabase("sqlite", dbPath, 4, 4)
	if err != nil {
		t.Fatalf("auth.OpenDatabase() error = %v", err)
	}
	t.Cleanup(func() { _ = authStore.Close() })
	if _, err := authStore.CreateUserWithRole(ctx, "admin", "change-me-123", auth.RoleAdmin); err != nil {
		t.Fatalf("CreateUserWithRole() error = %v", err)
	}

	now := time.Now().UTC().Truncate(time.Second)
	manager, err := auth.NewJWTManager(auth.JWTOptions{
		Secret:      []byte("0123456789abcdef0123456789abcdef"),
		TTL:         time.Hour,
		MaxLifetime: 3 * time.Hour,
		Now:         func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("NewJWTManager() error = %v", err)
	}
	mux := http.NewServeMux()
	RegisterRoutes(mux, nil, RouteOptions{
		AuthStore:           authStore,
		MonitorJWT:          manager,
		MonitorAuthVerifier: auth.NewSessionVerifier(manager, authStore),
		SessionTTL:          time.Hour,
		SecureMonitorCookie: true,
	})

	const origin = "https://10.2.68.223:28443"
	login := httptest.NewRequest(http.MethodPost, origin+"/api/auth/login", strings.NewReader(`{"username":"admin","password":"change-me-123"}`))
	login.Header.Set("Origin", origin)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, login)
	if rec.Code != http.StatusOK {
		t.Fatalf("login status = %d body=%s", rec.Code, rec.Body.String())
	}
	var first *http.Cookie
	for _, cookie := range rec.Result().Cookies() {
		if strings.HasPrefix(cookie.Name, monitorSessionCookie+"_") {
			first = cookie
		}
	}
	if first == nil || first.Value == "" || first.Path != "/api" || !first.HttpOnly || !first.Secure {
		t.Fatalf("login cookie = %+v", first)
	}
	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name != first.Name && cookie.Value != "" {
			t.Fatalf("login also set a foreign-origin session cookie: %+v", cookie)
		}
	}

	now = now.Add(5 * time.Minute)
	check := monitorOriginRequest(http.MethodGet, origin, "/api/auth/check")
	check.AddCookie(first)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, check)
	if rec.Code != http.StatusOK {
		t.Fatalf("check after renewal window status = %d body=%s", rec.Code, rec.Body.String())
	}
	var renewed *http.Cookie
	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name == first.Name {
			renewed = cookie
		}
	}
	if renewed == nil || renewed.Value == "" || renewed.Value == first.Value {
		t.Fatalf("rolling renewal did not set a replacement for %s: %+v", first.Name, rec.Result().Cookies())
	}
	if renewed.Path != "/api" || !renewed.HttpOnly || !renewed.Secure || renewed.MaxAge <= 0 || renewed.MaxAge > 3600 {
		t.Fatalf("renewed cookie attributes = %+v", renewed)
	}
	if len(rec.Result().Cookies()) != 1 {
		t.Fatalf("renewal set unrelated cookies: %+v", rec.Result().Cookies())
	}
}

func TestMonitorAuthBackendFailureIs503NotSessionExpiry(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "control.sqlite3")
	if err := auth.MigrateDatabaseUp("sqlite", dbPath, 0); err != nil {
		t.Fatalf("auth.MigrateDatabaseUp() error = %v", err)
	}
	authStore, err := auth.OpenDatabase("sqlite", dbPath, 4, 4)
	if err != nil {
		t.Fatalf("auth.OpenDatabase() error = %v", err)
	}
	if _, err := authStore.CreateUserWithRole(ctx, "admin", "change-me-123", auth.RoleAdmin); err != nil {
		t.Fatalf("CreateUserWithRole() error = %v", err)
	}
	manager, err := auth.NewJWTManager(auth.JWTOptions{Secret: []byte("0123456789abcdef0123456789abcdef"), TTL: time.Hour})
	if err != nil {
		t.Fatalf("NewJWTManager() error = %v", err)
	}
	principal, err := authStore.AuthenticatePassword(ctx, "admin", "change-me-123")
	if err != nil {
		t.Fatalf("AuthenticatePassword() error = %v", err)
	}
	issued, err := manager.IssueToken(principal)
	if err != nil {
		t.Fatalf("IssueToken() error = %v", err)
	}
	mux := http.NewServeMux()
	RegisterRoutes(mux, nil, RouteOptions{
		AuthStore:           authStore,
		MonitorJWT:          manager,
		MonitorAuthVerifier: auth.NewSessionVerifier(manager, authStore),
		SessionTTL:          time.Hour,
	})
	if err := authStore.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}

	req := monitorOriginRequest(http.MethodGet, "https://10.2.68.223:28443", "/api/auth/check")
	req.AddCookie(&http.Cookie{Name: monitorSessionCookieNameForRequest(req), Value: issued.Token})
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("backend failure status = %d body=%s, want 503", rec.Code, rec.Body.String())
	}
	var payload map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode 503 body: %v", err)
	}
	if payload["code"] != "auth_unavailable" || rec.Header().Get("WWW-Authenticate") != "" {
		t.Fatalf("backend failure body=%v headers=%v, want auth_unavailable without a 401 challenge", payload, rec.Header())
	}
	if len(rec.Result().Cookies()) != 0 {
		t.Fatalf("backend failure touched cookies: %+v", rec.Result().Cookies())
	}
}
