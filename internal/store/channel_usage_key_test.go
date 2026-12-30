package store

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/pkg/recordfile"
)

func writeChannelUsageLog(t *testing.T, st *Store, dir, name, channelID, selectedUpstreamID, credentialID, model string, tokens int, at time.Time) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("test"), 0o644); err != nil {
		t.Fatalf("WriteFile(%q) error = %v", path, err)
	}
	header := recordfile.RecordHeader{
		Version: "LLM_PROXY_V3",
		Meta: recordfile.MetaData{
			RequestID:          name,
			Time:               at,
			Model:              model,
			URL:                "/v1/chat/completions",
			Method:             "POST",
			StatusCode:         200,
			DurationMs:         100,
			TTFTMs:             20,
			SelectedUpstreamID: selectedUpstreamID,
			ChannelID:          channelID,
			CredentialID:       credentialID,
		},
		Usage: recordfile.UsageInfo{TotalTokens: tokens},
	}
	if err := st.UpsertLogWithGrouping(path, header, GroupingInfo{}); err != nil {
		t.Fatalf("UpsertLogWithGrouping(%q) error = %v", name, err)
	}
}

func TestChannelUsageGroupsMultiKeyRowsByChannel(t *testing.T) {
	dir := t.TempDir()
	st, err := newSQLiteTestStore(dir)
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()
	if _, err := st.UpsertChannelConfig(ChannelConfigRecord{
		ID: "chan", Name: "Channel", BaseURL: "https://example.invalid/v1", ProviderPreset: "openrouter", Enabled: true,
	}); err != nil {
		t.Fatalf("UpsertChannelConfig() error = %v", err)
	}
	if _, err := st.UpsertChannelModel("chan", ChannelModelRecord{Model: "m", Source: "manual", Enabled: true}); err != nil {
		t.Fatalf("UpsertChannelModel() error = %v", err)
	}
	now := time.Now().UTC()
	// A legacy single-key row (only selected_upstream_id) and a new multi-key
	// row (channel_id = chan, selected_upstream_id = route target). Both must
	// count toward the same channel.
	writeChannelUsageLog(t, st, dir, "legacy.http", "", "chan", "", "m", 10, now.Add(-2*time.Minute))
	writeChannelUsageLog(t, st, dir, "multi-One.http", "chan", "chan:key-one", "key-one", "m", 20, now.Add(-time.Minute))
	writeChannelUsageLog(t, st, dir, "multi-Two.http", "chan", "chan:key-two", "key-two", "m", 30, now)
	// A different channel's multi-key row (channel_id is authoritative even
	// though the route target prefix might look similar).
	writeChannelUsageLog(t, st, dir, "other.http", "other", "other:key", "key", "m", 100, now)

	summary, err := st.GetChannelUsageSummary("chan", time.Time{})
	if err != nil {
		t.Fatalf("GetChannelUsageSummary() error = %v", err)
	}
	if summary.RequestCount != 3 || summary.TotalTokens != 60 {
		t.Fatalf("channel summary = %+v, want 3 requests / 60 tokens", summary)
	}
	summaries, err := st.GetChannelUsageSummaries(time.Time{})
	if err != nil {
		t.Fatalf("GetChannelUsageSummaries() error = %v", err)
	}
	if got := summaries["chan"]; got.RequestCount != 3 || got.TotalTokens != 60 {
		t.Fatalf("grouped channel summary = %+v, want 3 requests / 60 tokens", got)
	}
	modelUsage, err := st.GetChannelModelUsage("chan", time.Time{})
	if err != nil {
		t.Fatalf("GetChannelModelUsage() error = %v", err)
	}
	if len(modelUsage) != 1 || modelUsage[0].Model != "m" || modelUsage[0].Summary.RequestCount != 3 || modelUsage[0].Summary.TotalTokens != 60 {
		t.Fatalf("channel model usage = %+v, want m with 3 requests / 60 tokens", modelUsage)
	}
}

// insertChannelUsagePlanRows seeds enough rows across many channels that SQLite
// has a reason to choose the expression index for a channel-scoped query. A
// mix of legacy rows (channel_id empty, selected_upstream_id = channel) and
// multi-key rows (channel_id = channel, selected_upstream_id = route target)
// also keeps the expression matching both storage shapes.
func insertChannelUsagePlanRows(t *testing.T, st *Store, now time.Time) {
	t.Helper()
	tx, err := st.db.Begin()
	if err != nil {
		t.Fatalf("begin plan fixture transaction: %v", err)
	}
	defer tx.Rollback()
	for i := 0; i < 400; i++ {
		channelID := fmt.Sprintf("chan-%02d", i%20)
		selectedUpstreamID := fmt.Sprintf("%s:key-%03d", channelID, i)
		if i%5 == 0 {
			// Legacy single-key row: only selected_upstream_id carries the channel.
			selectedUpstreamID = channelID
			channelID = ""
		}
		path := fmt.Sprintf("/tmp/plan-%03d.http", i)
		if _, err := tx.Exec(`
			INSERT INTO logs (
				path, trace_id, mod_time_ns, file_size, version, request_id, recorded_at,
				model, url, method, status_code, duration_ms, ttft_ms, client_ip,
				content_length, error_text, prompt_tokens, completion_tokens,
				total_tokens, cached_tokens, req_header_len, req_body_len,
				res_header_len, res_body_len, selected_upstream_id, channel_id
			) VALUES (
				?, ?, 0, 0, 'LLM_PROXY_V3', ?, ?, 'm', '/v1/chat/completions', 'POST',
				200, 100, 20, '127.0.0.1', 0, '', 0, 0, 10, 0, 0, 0, 0, 0, ?, ?
			)`,
			path,
			fmt.Sprintf("trace-%03d", i),
			fmt.Sprintf("request-%03d", i),
			now.Add(-time.Duration(i)*time.Second).UTC().Format(timeLayout),
			selectedUpstreamID,
			channelID,
		); err != nil {
			t.Fatalf("insert plan fixture row %d: %v", i, err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit plan fixture transaction: %v", err)
	}
	if _, err := st.db.Exec(`ANALYZE logs`); err != nil {
		t.Fatalf("ANALYZE logs: %v", err)
	}
}

func explainQueryPlan(t *testing.T, st *Store, query string, args ...any) string {
	t.Helper()
	rows, err := st.db.Query(`EXPLAIN QUERY PLAN `+query, args...)
	if err != nil {
		t.Fatalf("EXPLAIN QUERY PLAN error = %v\nquery: %s", err, query)
	}
	defer rows.Close()
	var details []string
	for rows.Next() {
		var (
			id, parent, notUsed int
			detail              string
		)
		if err := rows.Scan(&id, &parent, &notUsed, &detail); err != nil {
			t.Fatalf("scan EXPLAIN QUERY PLAN row: %v", err)
		}
		details = append(details, detail)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate EXPLAIN QUERY PLAN rows: %v", err)
	}
	return strings.Join(details, "\n")
}

func TestChannelUsageScopedQueryUsesChannelUsageIndex(t *testing.T) {
	dir := t.TempDir()
	st, err := newSQLiteTestStore(dir)
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()
	now := time.Now().UTC()
	insertChannelUsagePlanRows(t, st, now)

	since := now.Add(-time.Hour).UTC().Format(timeLayout)

	for _, tc := range []struct {
		channelID string
		wantRows  int
	}{
		{channelID: "chan-03", wantRows: 20}, // multi-key rows: channel_id is authoritative
		{channelID: "chan-00", wantRows: 20}, // legacy rows: channel_id is empty, fall back to selected_upstream_id
	} {
		t.Run(tc.channelID, func(t *testing.T) {
			where, args := channelUsageScope(tc.channelID)

			trendPlan := explainQueryPlan(t, st, `
				SELECT recorded_at, status_code, total_tokens, prompt_tokens, completion_tokens, model, ttft_ms, duration_ms
				FROM logs
				WHERE `+where+` AND recorded_at >= ?
				ORDER BY recorded_at ASC`, append(append([]any(nil), args...), since)...)
			t.Logf("channel %s trend plan:\n%s", tc.channelID, trendPlan)
			if !strings.Contains(trendPlan, "tracelog_channel_usage_key_recorded_at") {
				t.Fatalf("channel trend plan does not use tracelog_channel_usage_key_recorded_at:\n%s", trendPlan)
			}

			summaryPlan := explainQueryPlan(t, st, `
				SELECT COUNT(*)
				FROM logs
				WHERE `+where+` AND recorded_at >= ?`, append(append([]any(nil), args...), since)...)
			t.Logf("channel %s summary plan:\n%s", tc.channelID, summaryPlan)
			if !strings.Contains(summaryPlan, "tracelog_channel_usage_key_recorded_at") {
				t.Fatalf("channel summary plan does not use tracelog_channel_usage_key_recorded_at:\n%s", summaryPlan)
			}

			summary, err := st.GetChannelUsageSummary(tc.channelID, now.Add(-time.Hour))
			if err != nil {
				t.Fatalf("GetChannelUsageSummary(%q) error = %v", tc.channelID, err)
			}
			if summary.RequestCount != tc.wantRows {
				t.Fatalf("GetChannelUsageSummary(%q).RequestCount = %d, want %d", tc.channelID, summary.RequestCount, tc.wantRows)
			}
		})
	}

	t.Run("grouped query", func(t *testing.T) {
		groupExpr := usageSummaryGroupKeys["channel"]
		plan := explainQueryPlan(t, st, `
			SELECT `+groupExpr+`, COUNT(*)
			FROM logs
			WHERE recorded_at >= ?
			GROUP BY `+groupExpr, since)
		t.Logf("grouped channel query plan:\n%s", plan)
		// The grouped query is a full-window scan and may sort or scan the
		// expression index; either way it must remain a valid plan and return
		// the same grouped results as before the expression change.
		summaries, err := st.GetChannelUsageSummaries(now.Add(-time.Hour))
		if err != nil {
			t.Fatalf("GetChannelUsageSummaries() error = %v", err)
		}
		for _, channelID := range []string{"chan-03", "chan-00"} {
			if got := summaries[channelID]; got.RequestCount != 20 {
				t.Fatalf("%s grouped summary = %+v, want 20 requests", channelID, got)
			}
		}
	})
}
