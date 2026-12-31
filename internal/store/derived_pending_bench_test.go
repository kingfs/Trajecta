package store

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/pkg/recordfile"
)

// BenchmarkDerivedRefreshBatchMerge measures one synchronous drain for 32
// traces when they all belong to one session (one whole-session rebuild) versus
// 32 distinct sessions (32 rebuilds). The pending table deduplicates by
// (kind, session), so the same-session case does the work once instead of once
// per trace.
func BenchmarkDerivedRefreshBatchMerge(b *testing.B) {
	const traces = 32
	for _, tc := range []struct {
		name     string
		sessions int
	}{
		{name: "same-session", sessions: 1},
		{name: "distinct-sessions", sessions: traces},
	} {
		b.Run(tc.name, func(b *testing.B) {
			dir := b.TempDir()
			st, err := newSQLiteTestStore(dir)
			if err != nil {
				b.Fatalf("newSQLiteTestStore() error = %v", err)
			}
			defer func() { _ = st.Close() }()

			base := time.Date(2026, 12, 30, 20, 0, 0, 0, time.UTC)
			names := make([]string, 0, tc.sessions)
			for i := 0; i < tc.sessions; i++ {
				names = append(names, fmt.Sprintf("bench-session-%d", i))
			}
			for i := 0; i < traces; i++ {
				session := names[i%tc.sessions]
				name := fmt.Sprintf("bench-%d.http", i)
				path := filepath.Join(dir, name)
				if err := os.WriteFile(path, []byte("bench"), 0o644); err != nil {
					b.Fatalf("write cassette: %v", err)
				}
				header := recordfile.RecordHeader{
					Version: "LLM_PROXY_V3",
					Meta: recordfile.MetaData{
						RequestID:  fmt.Sprintf("bench-request-%d", i),
						Time:       base.Add(time.Duration(i) * time.Second),
						Model:      "gpt-bench",
						Provider:   "openai_compatible",
						Operation:  "responses",
						Endpoint:   "/v1/responses",
						URL:        "/v1/responses",
						Method:     http.MethodPost,
						StatusCode: http.StatusOK,
						DurationMs: 100,
						TTFTMs:     20,
					},
					Usage: recordfile.UsageInfo{TotalTokens: 10},
				}
				if err := st.UpsertLogWithGrouping(path, header, GroupingInfo{SessionID: session, SessionSource: "bench"}); err != nil {
					b.Fatalf("UpsertLogWithGrouping() error = %v", err)
				}
			}
			st.FlushDerivedRefresh()

			now := time.Now().UTC()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				b.StopTimer()
				if _, err := st.db.Exec(`DELETE FROM session_summaries`); err != nil {
					b.Fatalf("clear session_summaries: %v", err)
				}
				if _, err := st.db.Exec(`DELETE FROM derived_refresh_pending`); err != nil {
					b.Fatalf("clear pending marks: %v", err)
				}
				for _, session := range names {
					if _, err := st.db.Exec(`
						INSERT INTO derived_refresh_pending (
							kind, target_key, revision, attempts, next_attempt_at, last_error, updated_at
						) VALUES (?, ?, 1, 0, ?, '', ?)
					`, derivedKindSessionSummaries, session, now, now); err != nil {
						b.Fatalf("seed pending mark: %v", err)
					}
				}
				b.StartTimer()
				st.FlushDerivedRefresh()
			}
			b.ReportMetric(float64(tc.sessions), "rebuilds/op")
		})
	}
}
