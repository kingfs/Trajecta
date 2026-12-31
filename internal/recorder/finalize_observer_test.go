package recorder

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kingfs/Trajecta/pkg/recordfile"
)

func TestUsageFromHeaderPreservesCachedTokens(t *testing.T) {
	got := usageFromHeader(UsageInfo{
		PromptTokens:       100,
		CompletionTokens:   20,
		TotalTokens:        120,
		PromptTokenDetails: &recordfile.PromptTokenDetails{CachedTokens: 64},
	})
	if got.InputTokens != 100 || got.OutputTokens != 20 || got.TotalTokens != 120 || got.CacheReadTokens != 64 {
		t.Fatalf("usageFromHeader() = %+v, want cached tokens preserved", got)
	}
}

func TestNotifyFinalizeFailureAnswersObserver(t *testing.T) {
	var notifications []FinalizeNotification
	ctx := WithFinalizeObserver(
		httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil).Context(),
		FinalizeObserver{Finalized: func(notification FinalizeNotification) {
			notifications = append(notifications, notification)
		}},
	)
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil).WithContext(ctx)
	NotifyFinalizeFailure(req, errors.New("disk full"))

	if len(notifications) != 1 {
		t.Fatalf("failure notifications = %d, want 1", len(notifications))
	}
	if notifications[0].TraceID != "" || notifications[0].ExchangeKind != "entry" || notifications[0].Error != "disk full" {
		t.Fatalf("failure notification = %+v", notifications[0])
	}
}

func TestAbortIncompleteRecordingNotifiesObserverOnce(t *testing.T) {
	rec := New(t.TempDir(), false, nil)
	var notifications []FinalizeNotification
	info := &LogInfo{
		Path: filepath.Join(rec.OutputDir, "aborted.http"),
		Header: RecordHeader{
			Meta: recordfile.MetaData{ExchangeKind: "entry"},
		},
		finalizeObserver: &FinalizeObserver{
			Finalized: func(notification FinalizeNotification) {
				notifications = append(notifications, notification)
			},
		},
	}

	if err := rec.AbortIncompleteRecording(info, "write response body", errors.New("disk full")); err == nil {
		t.Fatal("AbortIncompleteRecording() error = nil, want the cause")
	}
	if len(notifications) != 1 {
		t.Fatalf("finalize notifications = %d, want 1", len(notifications))
	}
	if notifications[0].TraceID != "" {
		t.Fatalf("aborted notification trace id = %q, want empty", notifications[0].TraceID)
	}
	if notifications[0].ExchangeKind != "entry" {
		t.Fatalf("aborted notification exchange kind = %q, want entry", notifications[0].ExchangeKind)
	}
	if !strings.Contains(notifications[0].Error, "disk full") {
		t.Fatalf("aborted notification error = %q, want the abort cause", notifications[0].Error)
	}

	// A second abort must not report the same recording twice.
	_ = rec.AbortIncompleteRecording(info, "write response body", errors.New("disk full"))
	if len(notifications) != 1 {
		t.Fatalf("finalize notifications after second abort = %d, want 1", len(notifications))
	}
}
