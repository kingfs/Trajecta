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
// are only inserted and read. The database has no trigger/constraint and ent
// still generates update/delete builders, so a regression would otherwise be
// silent. The guard fails if production code under internal/ or cmd/ starts
// updating/deleting rows, names the generated ent entity, or adds any
// *store.Store method in a file touching the operation-audit surface other than
// the two explicit entry points (plus the SQLite schema upgrade hook, which
// only creates the table/indexes).
func TestOperationAuditRemainsAppendOnlyInProductionCode(t *testing.T) {
	root := filepath.Join("..", "..")
	entityIdentifier := regexp.MustCompile(`\bOperationAuditLog\b|operationauditlog\.(?:Update|Delete|DeleteOne|DeleteID)|dao\.OperationAuditLog`)
	forbiddenSQL := regexp.MustCompile(`(?i)\b(?:UPDATE|DELETE\s+FROM|TRUNCATE|DROP\s+TABLE(?:\s+IF\s+EXISTS)?)\s+operation_audit_logs\b`)
	storeMethod := regexp.MustCompile(`func \(s \*Store\) ([A-Za-z0-9_]+)\(`)
	auditSurface := regexp.MustCompile(`operation_audit_logs|OperationAuditRecord|OperationAuditFilter|OperationAuditCursor|OperationAuditPage|InsertOperationAudit|ListOperationAudits`)
	allowedMethods := map[string]bool{
		"InsertOperationAudit":      true,
		"ListOperationAudits":       true,
		"applySQLiteSchemaUpgrades": true,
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
			if entityIdentifier.MatchString(text) {
				t.Errorf("%s references the generated OperationAuditLog entity or its update/delete builders; use the raw insert/list path", path)
			}
			if forbiddenSQL.MatchString(text) {
				t.Errorf("%s contains an update/delete/truncate statement for operation_audit_logs", path)
			}
			if strings.HasPrefix(filepath.ToSlash(path), "internal/store/") && auditSurface.MatchString(text) {
				for _, match := range storeMethod.FindAllStringSubmatch(text, -1) {
					if !allowedMethods[match[1]] {
						t.Errorf("%s adds Store.%s on a file touching operation audit; only InsertOperationAudit and ListOperationAudits are allowed", path, match[1])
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
