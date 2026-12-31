package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/auth"
	"github.com/kingfs/Trajecta/internal/config"
)

// TestManagementMuxKeepsProxyTokensOffMCP pins the audience split: the token an
// operator hands to an SDK is scoped to the forwarding plane, so it must not be
// accepted by the read-mostly MCP surface even though both use the same auth
// store.
func TestManagementMuxKeepsProxyTokensOffMCP(t *testing.T) {
	t.Parallel()

	st, err := newTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()

	cfg := &config.Config{}
	cfg.Monitor.Port = "8081"
	cfg.MCP.Enabled = true
	cfg.MCP.Path = "/mcp"
	authStore := newTestAuthStore(t)
	defer authStore.Close()

	ctx := context.Background()
	proxyToken, err := authStore.CreateToken(ctx, "admin", "sdk", auth.ScopeProxy, time.Hour)
	if err != nil {
		t.Fatalf("CreateToken(proxy) error = %v", err)
	}
	mcpToken, err := authStore.CreateToken(ctx, "admin", "mcp-client", auth.ScopeMCP, time.Hour)
	if err != nil {
		t.Fatalf("CreateToken(mcp) error = %v", err)
	}

	mux := newManagementMuxWithSecretMappings(st, nil, cfg, nil, nil, nil, nil, nil, nil, authStore)
	postMCP := func(token string) int {
		req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("Authorization", "Bearer "+token)
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, req)
		return rr.Code
	}

	if code := postMCP(proxyToken.Token); code != http.StatusUnauthorized {
		t.Fatalf("proxy-scoped token on /mcp = %d, want 401", code)
	}
	if code := postMCP(mcpToken.Token); code == http.StatusUnauthorized {
		t.Fatalf("mcp-scoped token on /mcp = 401, want the auth gate to accept it")
	}
}

// TestManagementMuxEndsSessionOnPasswordChange proves the store-backed session
// verifier is wired into the real mux: a password reset invalidates the JWT that
// was issued before it, and a demotion applies on the next request.
func TestManagementMuxEndsSessionOnPasswordChange(t *testing.T) {
	t.Parallel()

	st, err := newTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()

	cfg := &config.Config{}
	cfg.Monitor.Port = "8081"
	authStore := newTestAuthStore(t)
	defer authStore.Close()
	mux := newManagementMuxWithSecretMappings(st, nil, cfg, nil, nil, nil, nil, nil, nil, authStore)

	login := func(password string) string {
		req := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(`{"username":"admin","password":"`+password+`"}`))
		req.Header.Set("Origin", "http://example.com")
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, req)
		if rr.Code != http.StatusOK {
			t.Fatalf("login(%q) = %d; body=%s", password, rr.Code, rr.Body.String())
		}
		for _, cookie := range rr.Result().Cookies() {
			if strings.HasPrefix(cookie.Name, "trajecta_monitor_session_") && cookie.Path == "/api" && cookie.Value != "" {
				if !cookie.Secure || !cookie.HttpOnly {
					t.Fatalf("insecure cookie: %+v", cookie)
				}
				return cookie.Value
			}
		}
		t.Fatal("login did not set session cookie")
		return ""
	}
	check := func(token string) int {
		req := httptest.NewRequest(http.MethodGet, "/api/auth/check", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, req)
		return rr.Code
	}

	token := login("change-me-123")
	if code := check(token); code != http.StatusOK {
		t.Fatalf("check(fresh session) = %d, want 200", code)
	}
	if err := authStore.ResetPassword(context.Background(), "admin", "new-password-123"); err != nil {
		t.Fatalf("ResetPassword() error = %v", err)
	}
	if code := check(token); code != http.StatusUnauthorized {
		t.Fatalf("check(old session after password reset) = %d, want 401", code)
	}

	fresh := login("new-password-123")
	if code := check(fresh); code != http.StatusOK {
		t.Fatalf("check(fresh session after reset) = %d, want 200", code)
	}
	if err := authStore.SetUserRole(context.Background(), "admin", auth.RoleViewer); err != nil {
		t.Fatalf("SetUserRole() error = %v", err)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/system/runtime", nil)
	req.Header.Set("Authorization", "Bearer "+fresh)
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, req)
	if rr.Code != http.StatusForbidden {
		t.Fatalf("admin route after demotion = %d, want 403", rr.Code)
	}
}
