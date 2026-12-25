package store

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestOperationAuditRemainsAppendOnlyInProductionCode guards the application
// layer boundary documented in docs/ARCHITECTURE.md: operation_audit_logs rows
// are only inserted and read, except for the single explicit cleanup command
// (CountOperationAuditsBefore/DeleteOperationAuditsBefore, called only from
// `db cleanup operation-audits`). The database has no trigger/constraint and
// ent still generates update/delete builders, so a regression would otherwise
// be silent. The guard fails if production code under internal/ or cmd/ starts
// updating rows, names the generated ent entity, adds any other
// *store.Store method in a file touching the operation-audit surface, or calls
// the cleanup delete outside the CLI cleanup command.
func TestOperationAuditRemainsAppendOnlyInProductionCode(t *testing.T) {
	root := filepath.Join("..", "..")
	entityIdentifier := regexp.MustCompile(`\bOperationAuditLog\b|operationauditlog\.(?:Update|Delete|DeleteOne|DeleteID)|dao\.OperationAuditLog`)
	forbiddenSQL := regexp.MustCompile(`(?i)\b(?:UPDATE|TRUNCATE|DROP\s+TABLE(?:\s+IF\s+EXISTS)?)\s+operation_audit_logs\b|\bDELETE\s+FROM\s+operation_audit_logs\b`)
	cleanupCall := regexp.MustCompile(`\bDeleteOperationAuditsBefore\s*\(`)
	// The single allowed mutation, pinned exactly and only inside
	// DeleteOperationAuditsBefore's body.
	cleanupStmt := "DELETE FROM operation_audit_logs WHERE occurred_at < ?"
	cleanupFunc := "func (s *Store) DeleteOperationAuditsBefore("
	storeMethod := regexp.MustCompile(`func \(s \*Store\) ([A-Za-z0-9_]+)\(`)
	auditSurface := regexp.MustCompile(`operation_audit_logs|OperationAuditRecord|OperationAuditFilter|OperationAuditCursor|OperationAuditPage|InsertOperationAudit|ListOperationAudits`)
	allowedMethods := map[string]bool{
		"InsertOperationAudit":        true,
		"ListOperationAudits":         true,
		"CountOperationAuditsBefore":  true,
		"DeleteOperationAuditsBefore": true,
		"applySQLiteSchemaUpgrades":   true,
	}

	for _, top := range []string{"internal", "cmd"} {
		base := filepath.Join(root, top)
		err := filepath.WalkDir(base, func(path string, entry os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") || strings.HasSuffix(entry.Name(), "_test.go") {
				return nil
			}
			data, readErr := os.ReadFile(path)
			if readErr != nil {
				return readErr
			}
			text := string(data)
			rel, relErr := filepath.Rel(root, path)
			if relErr != nil {
				rel = path
			}
			rel = filepath.ToSlash(rel)
			if entityIdentifier.MatchString(text) {
				t.Errorf("%s references the generated OperationAuditLog entity or its update/delete builders; use the raw insert/list path", path)
			}
			auditText := text
			if rel == "internal/store/operation_audit_store.go" {
				if strings.Count(text, cleanupStmt) != 1 {
					t.Errorf("%s must contain exactly one %q statement", path, cleanupStmt)
				} else {
					funcStart := strings.Index(text, cleanupFunc)
					funcEnd := len(text)
					if funcStart >= 0 {
						if next := strings.Index(text[funcStart+1:], "\nfunc "); next >= 0 {
							funcEnd = funcStart + 1 + next
						}
					}
					stmtIdx := strings.Index(text, cleanupStmt)
					if funcStart < 0 || stmtIdx < funcStart || stmtIdx > funcEnd {
						t.Errorf("%s cleanup statement is outside DeleteOperationAuditsBefore", path)
					}
					auditText = strings.Replace(text, cleanupStmt, "", 1)
				}
			}
			if forbiddenSQL.MatchString(auditText) {
				t.Errorf("%s contains an update/delete/truncate statement for operation_audit_logs", path)
			}
			callText := strings.ReplaceAll(text, cleanupFunc, "")
			if cleanupCall.MatchString(callText) && rel != "internal/cli/db_cleanup.go" {
				t.Errorf("%s calls DeleteOperationAuditsBefore; only `db cleanup operation-audits --apply` may delete audit rows", path)
			}
			if strings.HasPrefix(filepath.ToSlash(path), "internal/store/") && auditSurface.MatchString(text) {
				for _, match := range storeMethod.FindAllStringSubmatch(text, -1) {
					if !allowedMethods[match[1]] {
						t.Errorf("%s adds Store.%s on a file touching operation audit; only InsertOperationAudit, ListOperationAudits, CountOperationAuditsBefore and DeleteOperationAuditsBefore are allowed", path, match[1])
					}
				}
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", base, err)
		}
	}
}
