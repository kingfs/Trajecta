package store

import (
	"context"
	"testing"
	"time"
)

func TestOperationAuditInsertListFiltersAndKeyset(t *testing.T) {
	st, err := newSQLiteTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	base := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	records := []OperationAuditRecord{
		{
			ID: "audit-1", OccurredAt: base, Source: "cli", ActorUsername: "alice", Action: "auth.user.create",
			TargetType: "user", TargetID: "bob", TargetLabel: "bob", Outcome: "success",
			ChangeSummaryJSON: `{"role":"viewer","enabled":true}`,
		},
		{
			ID: "audit-2", OccurredAt: base.Add(time.Minute), Source: "monitor", ActorUserID: 7, ActorUsername: "carol",
			ActorRole: "admin", Action: "channel.update", TargetType: "channel", TargetID: "alpha",
			TargetLabel: "Alpha", Outcome: "success", HTTPMethod: "PATCH", RoutePattern: "/api/channels/{channel_id}",
			RequestID: "req-2", ClientIP: "192.0.2.10", ChangeSummaryJSON: `{"enabled":false}`,
		},
		{
			ID: "audit-3", OccurredAt: base.Add(2 * time.Minute), Source: "monitor", ActorUserID: 8, ActorUsername: "dave",
			ActorRole: "viewer", Action: "channel.delete", TargetType: "channel", TargetID: "beta",
			Outcome: "denied", ErrorCode: "forbidden", HTTPMethod: "DELETE", RoutePattern: "/api/channels/{channel_id}",
			RequestID: "req-3",
		},
		{
			ID: "audit-4", OccurredAt: base.Add(3 * time.Minute), Source: "monitor", ActorUserID: 7, ActorUsername: "carol",
			ActorRole: "admin", Action: "channel.update", TargetType: "channel", TargetID: "gamma",
			Outcome: "failure", ErrorCode: "validation_failed", HTTPMethod: "PATCH",
			RoutePattern: "/api/channels/{channel_id}",
		},
	}
	for _, record := range records {
		if err := st.InsertOperationAudit(context.Background(), record); err != nil {
			t.Fatalf("InsertOperationAudit(%s) error = %v", record.ID, err)
		}
	}

	page, err := st.ListOperationAudits(context.Background(), OperationAuditFilter{})
	if err != nil {
		t.Fatalf("ListOperationAudits() error = %v", err)
	}
	if page.Total != 4 || page.Limit != 50 || len(page.Items) != 4 {
		t.Fatalf("unfiltered page = total %d limit %d items %d, want 4/50/4", page.Total, page.Limit, len(page.Items))
	}
	if page.Items[0].ID != "audit-4" || page.Items[3].ID != "audit-1" {
		t.Fatalf("order = %s..%s, want newest-first audit-4..audit-1", page.Items[0].ID, page.Items[3].ID)
	}
	if page.Items[0].OccurredAt.IsZero() || page.Items[0].CreatedAt.IsZero() {
		t.Fatalf("timestamps were not persisted: %+v", page.Items[0])
	}

	// Keyset paging: limit 2 gives a next cursor that continues without overlap.
	first, err := st.ListOperationAudits(context.Background(), OperationAuditFilter{Limit: 2})
	if err != nil {
		t.Fatalf("ListOperationAudits(first page) error = %v", err)
	}
	if len(first.Items) != 2 || !first.HasMore || first.NextCursor == "" {
		t.Fatalf("first page = %d items hasMore=%v cursor=%q, want 2/true/non-empty", len(first.Items), first.HasMore, first.NextCursor)
	}
	cursor, err := DecodeOperationAuditCursor(first.NextCursor)
	if err != nil {
		t.Fatalf("DecodeOperationAuditCursor() error = %v", err)
	}
	second, err := st.ListOperationAudits(context.Background(), OperationAuditFilter{Limit: 2, Cursor: cursor})
	if err != nil {
		t.Fatalf("ListOperationAudits(second page) error = %v", err)
	}
	if len(second.Items) != 2 || second.HasMore || second.Items[0].ID != "audit-2" || second.Items[1].ID != "audit-1" {
		t.Fatalf("second page = %+v, want audit-2, audit-1 and no more", second.Items)
	}
	if second.Total != 4 {
		t.Fatalf("second page total = %d, want the full filtered total 4", second.Total)
	}

	cases := []struct {
		name   string
		filter OperationAuditFilter
		want   []string
	}{
		{name: "actor username", filter: OperationAuditFilter{Actor: "carol"}, want: []string{"audit-4", "audit-2"}},
		{name: "actor numeric id", filter: OperationAuditFilter{Actor: "7"}, want: []string{"audit-4", "audit-2"}},
		{name: "action", filter: OperationAuditFilter{Action: "channel.update"}, want: []string{"audit-4", "audit-2"}},
		{name: "target type", filter: OperationAuditFilter{TargetType: "channel"}, want: []string{"audit-4", "audit-3", "audit-2"}},
		{name: "target id", filter: OperationAuditFilter{TargetType: "channel", TargetID: "alpha"}, want: []string{"audit-2"}},
		{name: "outcome", filter: OperationAuditFilter{Outcome: "denied"}, want: []string{"audit-3"}},
		{name: "source", filter: OperationAuditFilter{Source: "cli"}, want: []string{"audit-1"}},
		{name: "free text action", filter: OperationAuditFilter{Query: "channel."}, want: []string{"audit-4", "audit-3", "audit-2"}},
		{name: "free text target label", filter: OperationAuditFilter{Query: "alpha"}, want: []string{"audit-2"}},
		// route_pattern contains the literal "{channel_id}" so an underscore in q
		// must match it literally; "_" is not a SQL wildcard ("channel_x" finds nothing).
		{name: "free text literal underscore", filter: OperationAuditFilter{Query: "channel_id"}, want: []string{"audit-4", "audit-3", "audit-2"}},
		{name: "free text non-literal underscore", filter: OperationAuditFilter{Query: "channel_x"}, want: nil},
		{name: "since and until", filter: OperationAuditFilter{Since: base.Add(90 * time.Second), Until: base.Add(150 * time.Second)}, want: []string{"audit-3"}},
		{name: "since alone", filter: OperationAuditFilter{Since: base.Add(3 * time.Minute)}, want: []string{"audit-4"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotPage, err := st.ListOperationAudits(context.Background(), tc.filter)
			if err != nil {
				t.Fatalf("ListOperationAudits() error = %v", err)
			}
			got := make([]string, 0, len(gotPage.Items))
			for _, item := range gotPage.Items {
				got = append(got, item.ID)
			}
			if len(got) != len(tc.want) {
				t.Fatalf("ids = %v, want %v", got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("ids = %v, want %v", got, tc.want)
				}
			}
		})
	}
}

func TestOperationAuditRejectsInvalidSummaryAndRequiredFields(t *testing.T) {
	st, err := newSQLiteTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	base := OperationAuditRecord{
		ID: "audit-1", Action: "channel.update", Outcome: "success", OccurredAt: time.Now().UTC(),
	}
	bad := base
	bad.ChangeSummaryJSON = `["not","an","object"]`
	if err := st.InsertOperationAudit(context.Background(), bad); err == nil {
		t.Fatal("InsertOperationAudit(array summary) succeeded, want error")
	}
	missing := base
	missing.Action = ""
	if err := st.InsertOperationAudit(context.Background(), missing); err == nil {
		t.Fatal("InsertOperationAudit(no action) succeeded, want error")
	}
	missing = base
	missing.Outcome = ""
	if err := st.InsertOperationAudit(context.Background(), missing); err == nil {
		t.Fatal("InsertOperationAudit(no outcome) succeeded, want error")
	}
	// Empty summary defaults to an object and the row is readable.
	ok := base
	ok.ChangeSummaryJSON = ""
	if err := st.InsertOperationAudit(context.Background(), ok); err != nil {
		t.Fatalf("InsertOperationAudit(empty summary) error = %v", err)
	}
	page, err := st.ListOperationAudits(context.Background(), OperationAuditFilter{})
	if err != nil {
		t.Fatalf("ListOperationAudits() error = %v", err)
	}
	if len(page.Items) != 1 || page.Items[0].ChangeSummaryJSON != "{}" {
		t.Fatalf("stored summary = %q, want default object", page.Items[0].ChangeSummaryJSON)
	}
}
