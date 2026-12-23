package cli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/kingfs/Trajecta/internal/store"
)

func TestCLIAuthWritesRecordOperationAuditRows(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.yaml")
	authDBPath := filepath.Join(dir, "control.sqlite3")
	configBody := []byte(strings.TrimSpace(`
database:
  driver: "sqlite"
server:
  port: "8080"
monitor:
  port: ""
auth:
  database_path: "` + authDBPath + `"
debug:
  output_dir: "` + dir + `"
  mask_key: false
`))
	if err := os.WriteFile(configPath, configBody, 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	commands := [][]string{
		{"auth", "init-user", "-c", configPath, "--username", "admin", "--password", "change-me-123", "--role", "admin"},
		{"auth", "set-role", "-c", configPath, "--username", "admin", "--role", "viewer"},
		{"auth", "disable-user", "-c", configPath, "--username", "admin"},
		{"auth", "enable-user", "-c", configPath, "--username", "admin"},
		{"auth", "reset-password", "-c", configPath, "--username", "admin", "--password", "new-password-456"},
		{"auth", "create-token", "-c", configPath, "--username", "admin", "--name", "agent", "--scope", "mcp",
			"--allowed-models", "gpt-4o,claude-3-7-sonnet", "--rpm-limit", "12"},
	}
	for _, args := range commands {
		if code := run(args); code != 0 {
			t.Fatalf("run(%v) = %d, want 0", args, code)
		}
	}

	// A failing auth write (duplicate user) is also recorded, without the password.
	if code := run([]string{"auth", "init-user", "-c", configPath, "--username", "admin", "--password", "another-secret-789"}); code == 0 {
		t.Fatal("duplicate auth init-user exited 0, want failure")
	}
	// Dry runs must not create audit rows.
	beforeDryRun := listCLIArrayAudits(t, dir, authDBPath)
	if code := run([]string{"auth", "set-role", "-c", configPath, "--username", "admin", "--role", "viewer", "--dry-run"}); code != 0 {
		t.Fatalf("dry-run set-role = %d, want 0", code)
	}
	records := listCLIArrayAudits(t, dir, authDBPath)
	if len(records) != len(beforeDryRun) {
		t.Fatalf("dry-run wrote audit rows: before=%d after=%d", len(beforeDryRun), len(records))
	}

	byAction := map[string][]store.OperationAuditRecord{}
	for _, record := range records {
		byAction[record.Action] = append(byAction[record.Action], record)
		if record.Source != "cli" {
			t.Errorf("%s source = %q, want cli", record.Action, record.Source)
		}
		if strings.TrimSpace(record.ActorUsername) == "" {
			t.Errorf("%s actor_username empty, want the CLI OS user", record.Action)
		}
		if record.ActorUserID != 0 || record.ActorTokenID != 0 || record.ActorTokenPrefix != "" {
			t.Errorf("%s unexpectedly carries application actor/token ids: %+v", record.Action, record)
		}
		if record.HTTPMethod != "" || record.RoutePattern != "" {
			t.Errorf("%s unexpectedly carries HTTP request facts: %+v", record.Action, record)
		}
	}
	wantSuccess := map[string]struct {
		targetType  string
		targetID    string
		targetLabel string
		summary     string
	}{
		"auth.user.create":         {"user", "", "admin", `{"enabled":true,"role":"admin"}`},
		"auth.user.role.update":    {"user", "admin", "admin", `{"role":"viewer"}`},
		"auth.user.disable":        {"user", "admin", "admin", `{"enabled":false}`},
		"auth.user.enable":         {"user", "admin", "admin", `{"enabled":true}`},
		"auth.user.password.reset": {"user", "admin", "admin", `{"password_reset":true}`},
		"auth.token.create":        {"api_token", "", "agent", ""},
	}
	for action, want := range wantSuccess {
		events := byAction[action]
		var success *store.OperationAuditRecord
		for i := range events {
			if events[i].Outcome == "success" {
				success = &events[i]
				break
			}
		}
		if success == nil {
			t.Fatalf("%s has no success audit row; rows=%v", action, auditActions(records))
		}
		if success.TargetType != want.targetType || success.TargetLabel != want.targetLabel {
			t.Errorf("%s target = %s/%s, want %s/%s", action, success.TargetType, success.TargetLabel, want.targetType, want.targetLabel)
		}
		if want.targetID != "" && success.TargetID != want.targetID {
			t.Errorf("%s target_id = %q, want %q", action, success.TargetID, want.targetID)
		}
		if want.summary != "" && success.ChangeSummaryJSON != want.summary {
			t.Errorf("%s summary = %s, want %s", action, success.ChangeSummaryJSON, want.summary)
		}
		if action == "auth.token.create" {
			var summary map[string]any
			if err := json.Unmarshal([]byte(success.ChangeSummaryJSON), &summary); err != nil {
				t.Fatalf("decode token create summary %q: %v", success.ChangeSummaryJSON, err)
			}
			prefix, _ := summary["prefix"].(string)
			if summary["name"] != "agent" || summary["scope"] != "mcp" ||
				!regexp.MustCompile(`^sk-[A-Za-z0-9_-]{9}$`).MatchString(prefix) {
				t.Errorf("auth.token.create summary = %s, want name/scope and the 12-character display prefix", success.ChangeSummaryJSON)
			}
			if success.TargetID == "" {
				t.Errorf("auth.token.create target_id empty, want the created token id")
			}
			models, _ := summary["allowed_models"].([]any)
			// SanitizeChangeSummary sorts list values for deterministic storage.
			if len(models) != 2 || models[0] != "claude-3-7-sonnet" || models[1] != "gpt-4o" {
				t.Errorf("auth.token.create allowed_models = %#v, want sorted [claude-3-7-sonnet gpt-4o]", summary["allowed_models"])
			}
			if rpm, _ := summary["rpm_limit"].(float64); rpm != 12 {
				t.Errorf("auth.token.create rpm_limit = %#v, want 12", summary["rpm_limit"])
			}
		}
	}

	failures := byAction["auth.user.create"]
	var failure *store.OperationAuditRecord
	for i := range failures {
		if failures[i].Outcome == "failure" {
			failure = &failures[i]
			break
		}
	}
	if failure == nil {
		t.Fatalf("duplicate user failure was not audited; rows=%v", auditActions(records))
	}
	if failure.ErrorCode != "user_exists" {
		t.Fatalf("duplicate user error_code = %q, want user_exists", failure.ErrorCode)
	}

	raw := auditBlob(records)
	for _, secret := range []string{"change-me-123", "new-password-456", "another-secret-789"} {
		if strings.Contains(raw, secret) {
			t.Fatalf("operation audit rows leaked secret material %q: %s", secret, raw)
		}
	}
	// Only the 12-character display prefix may appear; a full sk- token (43
	// base64url body characters) must never reach an audit row.
	if regexp.MustCompile(`sk-[A-Za-z0-9_-]{13,}`).MatchString(raw) {
		t.Fatalf("operation audit rows leaked a full token rather than the display prefix: %s", raw)
	}
}

func listCLIArrayAudits(t *testing.T, outputDir, authDBPath string) []store.OperationAuditRecord {
	t.Helper()
	st, err := store.NewWithDatabase(outputDir, "sqlite", authDBPath, 4, 4)
	if err != nil {
		t.Fatalf("store.NewWithDatabase() error = %v", err)
	}
	defer st.Close()
	page, err := st.ListOperationAudits(context.Background(), store.OperationAuditFilter{Limit: 200})
	if err != nil {
		t.Fatalf("ListOperationAudits() error = %v", err)
	}
	return page.Items
}

func auditActions(records []store.OperationAuditRecord) []string {
	out := make([]string, 0, len(records))
	for _, record := range records {
		out = append(out, record.Action+":"+record.Outcome)
	}
	return out
}

func auditBlob(records []store.OperationAuditRecord) string {
	var builder strings.Builder
	for _, record := range records {
		builder.WriteString(record.Action)
		builder.WriteString("|")
		builder.WriteString(record.TargetID)
		builder.WriteString("|")
		builder.WriteString(record.TargetLabel)
		builder.WriteString("|")
		builder.WriteString(record.ChangeSummaryJSON)
		builder.WriteString("|")
		builder.WriteString(record.ErrorCode)
		builder.WriteString("\n")
	}
	return builder.String()
}
