package recorder

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/queue"
	"github.com/kingfs/Trajecta/internal/store"
)

const (
	maskAuditTestOriginal = "sk-test-ORIGINAL-9f8e7d6c5b4a3210"
	maskAuditTestStandIn  = "sk-test-STANDIN-0011223344556677"
	maskAuditTestRule     = "test.secret"
)

var maskAuditTestDetectedAt = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

type fakePublishedEvent struct {
	topic queue.EventTopic
	event queue.Event
}

type fakeSubscribeCall struct {
	topic queue.EventTopic
	opts  queue.EventConsumeOptions
}

// fakeEventBus records PublishEvent/SubscribeEvent calls. With deliver set it
// hands each delivered event to the subscriber handler and signals handled once
// the handler returns, which lets a test await a redelivery deterministically.
type fakeEventBus struct {
	mu           sync.Mutex
	publishErr   error
	subscribeErr error
	published    []fakePublishedEvent
	subscribes   []fakeSubscribeCall
	handlerErrs  []error

	deliver    chan queue.Event
	subscribed chan struct{}
	handled    chan struct{}
}

func (f *fakeEventBus) PublishEvent(ctx context.Context, topic queue.EventTopic, event queue.Event) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.published = append(f.published, fakePublishedEvent{topic: topic, event: event})
	return f.publishErr
}

func (f *fakeEventBus) SubscribeEvent(ctx context.Context, topic queue.EventTopic, opts queue.EventConsumeOptions, handler queue.EventHandler) error {
	f.mu.Lock()
	f.subscribes = append(f.subscribes, fakeSubscribeCall{topic: topic, opts: opts})
	deliver, subscribed, handled := f.deliver, f.subscribed, f.handled
	subscribeErr := f.subscribeErr
	f.mu.Unlock()

	if subscribed != nil {
		close(subscribed)
	}
	if subscribeErr != nil {
		return subscribeErr
	}
	if deliver == nil || handler == nil {
		<-ctx.Done()
		return nil
	}
	for {
		select {
		case <-ctx.Done():
			return nil
		case event, ok := <-deliver:
			if !ok {
				return nil
			}
			err := handler(ctx, event)
			f.mu.Lock()
			if err != nil {
				f.handlerErrs = append(f.handlerErrs, err)
			}
			f.mu.Unlock()
			if handled != nil {
				select {
				case handled <- struct{}{}:
				case <-ctx.Done():
					return nil
				}
			}
		}
	}
}

func (f *fakeEventBus) publishedEvents() []fakePublishedEvent {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]fakePublishedEvent(nil), f.published...)
}

func (f *fakeEventBus) subscribeCalls() []fakeSubscribeCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]fakeSubscribeCall(nil), f.subscribes...)
}

func (f *fakeEventBus) handlerErrors() []error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]error(nil), f.handlerErrs...)
}

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// prepareMaskAuditRecording prepares one cassette carrying a single masked
// credential pair, ready to hand to UpdateLogFile.
func prepareMaskAuditRecording(t *testing.T, rec *Recorder) *LogInfo {
	t.Helper()
	body := []byte(`{"model":"gpt-5","input":"hello"}`)
	req, err := http.NewRequest(http.MethodPost, "http://proxy.local/v1/responses", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("http.NewRequest() error = %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	info, err := rec.PrepareLogFileWithOptionsAndBody(req, PrepareOptions{SiteURL: "https://api.openai.com"}, body)
	if err != nil {
		t.Fatalf("PrepareLogFileWithOptionsAndBody() error = %v", err)
	}
	resHead := "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\n\r\n"
	resBody := `{"ok":true}`
	info.Header.Meta.StatusCode = 200
	info.Header.Meta.DurationMs = 12
	info.Header.Layout.ResHeaderLen = int64(len(resHead))
	info.Header.Layout.ResBodyLen = int64(len(resBody))
	info.MaskAudit = []store.CredentialMaskAuditRecord{{
		EventIndex: 0,
		Rule:       maskAuditTestRule,
		Vendor:     "TestVendor",
		Kind:       "api_key",
		Confidence: "high",
		Score:      95,
		Reasons:    "test_shape,context",
		Start:      53,
		End:        53 + len(maskAuditTestOriginal),
		Original:   maskAuditTestOriginal,
		StandIn:    maskAuditTestStandIn,
		DetectedAt: maskAuditTestDetectedAt,
	}}
	if _, err := info.File.Write([]byte("\n" + resHead + resBody)); err != nil {
		t.Fatalf("write cassette error = %v", err)
	}
	return info
}

func traceIDForRecording(t *testing.T, st *store.Store, info *LogInfo) string {
	t.Helper()
	entry, err := st.GetByRequestID(info.Header.Meta.RequestID)
	if err != nil {
		t.Fatalf("GetByRequestID() error = %v", err)
	}
	if entry.ID == "" {
		t.Fatal("indexed trace has an empty id")
	}
	return entry.ID
}

func assertMaskAuditRow(t *testing.T, st *store.Store, traceID, original, standIn string) {
	t.Helper()
	page, err := st.ListCredentialMaskAudits(store.CredentialMaskAuditFilter{TraceID: traceID})
	if err != nil {
		t.Fatalf("ListCredentialMaskAudits() error = %v", err)
	}
	if page.Total != 1 || len(page.Items) != 1 {
		t.Fatalf("audit rows = %d (items %d), want exactly 1", page.Total, len(page.Items))
	}
	item := page.Items[0]
	if item.Original != original {
		t.Errorf("original = %q, want %q", item.Original, original)
	}
	if item.StandIn != standIn {
		t.Errorf("stand_in = %q, want %q", item.StandIn, standIn)
	}
	if item.Rule != maskAuditTestRule || item.Vendor != "TestVendor" || item.Kind != "api_key" {
		t.Errorf("rule/vendor/kind = %q/%q/%q, want %q/TestVendor/api_key", item.Rule, item.Vendor, item.Kind, maskAuditTestRule)
	}
	if item.Confidence != "high" || item.Score != 95 || item.Reasons != "test_shape,context" {
		t.Errorf("confidence/score/reasons = %q/%d/%q", item.Confidence, item.Score, item.Reasons)
	}
	if item.Start != 53 || item.End != 53+len(original) || item.ValueLength != len(original) {
		t.Errorf("offsets/length = (%d, %d, %d), want (53, %d, %d)", item.Start, item.End, item.ValueLength, 53+len(original), len(original))
	}
	if !item.DetectedAt.Equal(maskAuditTestDetectedAt) {
		t.Errorf("detected_at = %s, want %s", item.DetectedAt, maskAuditTestDetectedAt)
	}
}

// TestUpdateLogFilePublishesSealedMaskAuditEvent pins the producer side: a
// recording that masked a credential publishes one mask.audit event keyed by
// its trace id, the payload carries no plaintext pair, and the rows are left to
// the consumer rather than written by the finalize path.
func TestUpdateLogFilePublishesSealedMaskAuditEvent(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()
	if mode := st.SecretStorageMode(); mode != "encrypted-local" {
		t.Fatalf("SecretStorageMode() = %q, want encrypted-local", mode)
	}

	bus := &fakeEventBus{}
	rec := New(dir, false, st)
	rec.SetEventBus(bus)

	info := prepareMaskAuditRecording(t, rec)
	if err := rec.UpdateLogFile(info); err != nil {
		t.Fatalf("UpdateLogFile() error = %v", err)
	}
	traceID := traceIDForRecording(t, st, info)

	published := bus.publishedEvents()
	if len(published) != 1 {
		t.Fatalf("published events = %d, want 1", len(published))
	}
	if published[0].topic != queue.EventMaskAudit {
		t.Fatalf("published topic = %q, want %q", published[0].topic, queue.EventMaskAudit)
	}
	event := published[0].event
	if event.ID != "mask.audit:"+traceID {
		t.Errorf("event.ID = %q, want %q", event.ID, "mask.audit:"+traceID)
	}
	if event.Kind != "mask.audit" {
		t.Errorf("event.Kind = %q, want mask.audit", event.Kind)
	}

	raw := string(event.Payload)
	if strings.Contains(raw, maskAuditTestOriginal) {
		t.Errorf("mask.audit payload leaked the original credential: %s", raw)
	}
	if strings.Contains(raw, maskAuditTestStandIn) {
		t.Errorf("mask.audit payload leaked the stand-in: %s", raw)
	}

	var payload queue.MaskAuditEvent
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		t.Fatalf("decode mask.audit payload: %v (payload %s)", err, raw)
	}
	if payload.TraceID != traceID {
		t.Errorf("payload.TraceID = %q, want %q", payload.TraceID, traceID)
	}
	if len(payload.Records) != 1 {
		t.Fatalf("payload records = %d, want 1", len(payload.Records))
	}
	record := payload.Records[0]
	if !record.Sealed {
		t.Error("record.Sealed = false, want true for encrypted-local storage")
	}
	if record.Original == "" || record.Original == maskAuditTestOriginal {
		t.Errorf("record.Original = %q, want sealed ciphertext", record.Original)
	}
	if record.StandIn == "" || record.StandIn == maskAuditTestStandIn {
		t.Errorf("record.StandIn = %q, want sealed ciphertext", record.StandIn)
	}
	if record.Rule != maskAuditTestRule || record.Vendor != "TestVendor" || record.Kind != "api_key" ||
		record.Confidence != "high" || record.Score != 95 || record.Reasons != "test_shape,context" ||
		record.EventIndex != 0 || record.Start != 53 || record.End != 53+len(maskAuditTestOriginal) {
		t.Errorf("payload metadata did not survive the event mapping: %+v", record)
	}
	if !record.DetectedAt.Equal(maskAuditTestDetectedAt) {
		t.Errorf("record.DetectedAt = %s, want %s", record.DetectedAt, maskAuditTestDetectedAt)
	}
	// The sealed values must be openable with the same store key: the consumer
	// depends on that round trip.
	original, err := st.TransferDecryptSecretString(record.Original)
	if err != nil || original != maskAuditTestOriginal {
		t.Errorf("unsealed original = %q, error = %v; want %q", original, err, maskAuditTestOriginal)
	}
	standIn, err := st.TransferDecryptSecretString(record.StandIn)
	if err != nil || standIn != maskAuditTestStandIn {
		t.Errorf("unsealed stand-in = %q, error = %v; want %q", standIn, err, maskAuditTestStandIn)
	}

	// Nothing was written locally: with a bus the consumer owns the row write.
	page, err := st.ListCredentialMaskAudits(store.CredentialMaskAuditFilter{TraceID: traceID})
	if err != nil {
		t.Fatalf("ListCredentialMaskAudits() error = %v", err)
	}
	if page.Total != 0 {
		t.Fatalf("audit rows written before consumption = %d, want 0", page.Total)
	}
}

// TestConsumeMaskAuditEventsWritesRowsAndIsIdempotent drives the consumer helper
// end to end: it subscribes the mask-audit-writers group, writes the rows and
// their notification from the published event, and a redelivery of the same
// event upserts instead of duplicating.
func TestConsumeMaskAuditEventsWritesRowsAndIsIdempotent(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()

	rec := New(dir, false, st)
	producer := &fakeEventBus{}
	rec.SetEventBus(producer)
	info := prepareMaskAuditRecording(t, rec)
	if err := rec.UpdateLogFile(info); err != nil {
		t.Fatalf("UpdateLogFile() error = %v", err)
	}
	traceID := traceIDForRecording(t, st, info)
	published := producer.publishedEvents()
	if len(published) != 1 {
		t.Fatalf("published events = %d, want 1", len(published))
	}
	event := published[0].event

	consumer := &fakeEventBus{
		deliver:    make(chan queue.Event, 2),
		subscribed: make(chan struct{}),
		handled:    make(chan struct{}, 2),
	}
	rec.SetEventBus(consumer)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- rec.ConsumeMaskAuditEvents(ctx, discardLogger())
	}()

	select {
	case <-consumer.subscribed:
	case <-time.After(2 * time.Second):
		cancel()
		t.Fatal("ConsumeMaskAuditEvents did not subscribe")
	}

	// First delivery writes the row and its notification.
	consumer.deliver <- event
	select {
	case <-consumer.handled:
	case <-time.After(2 * time.Second):
		cancel()
		t.Fatal("first mask.audit delivery was not handled")
	}
	assertMaskAuditRow(t, st, traceID, maskAuditTestOriginal, maskAuditTestStandIn)

	// A redelivered event must land on the same row.
	consumer.deliver <- event
	select {
	case <-consumer.handled:
	case <-time.After(2 * time.Second):
		cancel()
		t.Fatal("redelivered mask.audit event was not handled")
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("ConsumeMaskAuditEvents() error = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("ConsumeMaskAuditEvents did not exit after cancel")
	}

	if errs := consumer.handlerErrors(); len(errs) > 0 {
		t.Fatalf("mask audit handler errors = %v, want none", errs)
	}
	page, err := st.ListCredentialMaskAudits(store.CredentialMaskAuditFilter{TraceID: traceID})
	if err != nil {
		t.Fatalf("ListCredentialMaskAudits() error = %v", err)
	}
	if page.Total != 1 {
		t.Fatalf("audit rows after redelivery = %d, want 1", page.Total)
	}
	assertMaskAuditRow(t, st, traceID, maskAuditTestOriginal, maskAuditTestStandIn)

	calls := consumer.subscribeCalls()
	if len(calls) != 1 {
		t.Fatalf("SubscribeEvent calls = %d, want 1", len(calls))
	}
	if calls[0].topic != queue.EventMaskAudit {
		t.Errorf("subscribed topic = %q, want %q", calls[0].topic, queue.EventMaskAudit)
	}
	if calls[0].opts.Group != "mask-audit-writers" {
		t.Errorf("consumer group = %q, want mask-audit-writers", calls[0].opts.Group)
	}
	if calls[0].opts.AckWait != 2*time.Minute {
		t.Errorf("AckWait = %s, want 2m", calls[0].opts.AckWait)
	}
	if calls[0].opts.MaxDeliver != 10 {
		t.Errorf("MaxDeliver = %d, want 10", calls[0].opts.MaxDeliver)
	}
	if calls[0].opts.FetchTimeout != time.Second {
		t.Errorf("FetchTimeout = %s, want 1s", calls[0].opts.FetchTimeout)
	}

	sysEvent, err := st.GetSystemEventByFingerprint("secretmask:rule:test_secret")
	if err != nil {
		t.Fatalf("GetSystemEventByFingerprint() error = %v", err)
	}
	if sysEvent.Category != "credential_masked" || sysEvent.Source != "secretmask" || sysEvent.TraceID != traceID {
		t.Errorf("system event = (category %q, source %q, trace %q), want credential_masked/secretmask/%q",
			sysEvent.Category, sysEvent.Source, sysEvent.TraceID, traceID)
	}
}

// TestHandleMaskAuditEventWritesUnsealedValues pins that the consumer only
// decrypts values the producer marked as sealed, so a plaintext-mode deployment
// (no local key) still writes its audit rows.
func TestHandleMaskAuditEventWritesUnsealedValues(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()
	rec := New(dir, false, st)

	const traceID = "trace-unsealed"
	payload, err := json.Marshal(queue.MaskAuditEvent{
		TraceID: traceID,
		Records: []queue.MaskAuditRecord{{
			EventIndex: 1,
			Rule:       "test.unsealed",
			Vendor:     "TestVendor",
			Kind:       "api_key",
			Confidence: "medium",
			Score:      40,
			Reasons:    "unsealed",
			Start:      4,
			End:        13,
			Original:   "plain-secret",
			StandIn:    "plain-fake",
			DetectedAt: maskAuditTestDetectedAt,
		}},
	})
	if err != nil {
		t.Fatalf("json.Marshal() error = %v", err)
	}
	if err := rec.HandleMaskAuditEvent(context.Background(), queue.Event{
		ID:      "mask.audit:" + traceID,
		Kind:    "mask.audit",
		Payload: payload,
	}); err != nil {
		t.Fatalf("HandleMaskAuditEvent() error = %v", err)
	}

	page, err := st.ListCredentialMaskAudits(store.CredentialMaskAuditFilter{TraceID: traceID})
	if err != nil {
		t.Fatalf("ListCredentialMaskAudits() error = %v", err)
	}
	if page.Total != 1 || len(page.Items) != 1 {
		t.Fatalf("audit rows = %d (items %d), want 1", page.Total, len(page.Items))
	}
	item := page.Items[0]
	if item.Original != "plain-secret" || item.StandIn != "plain-fake" {
		t.Errorf("pair = (%q, %q), want (plain-secret, plain-fake)", item.Original, item.StandIn)
	}
	if item.EventIndex != 1 || item.Rule != "test.unsealed" || item.Score != 40 {
		t.Errorf("metadata = (event_index %d, rule %q, score %d)", item.EventIndex, item.Rule, item.Score)
	}
}

// TestUpdateLogFileFallsBackToAuditQueueWhenPublishFails pins that a broker
// failure never drops an audit: the publish is attempted, the warning path runs,
// and the batch still lands through the in-process audit writer.
func TestUpdateLogFileFallsBackToAuditQueueWhenPublishFails(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()

	bus := &fakeEventBus{publishErr: errors.New("broker unavailable")}
	rec := New(dir, false, st)
	rec.SetEventBus(bus)

	info := prepareMaskAuditRecording(t, rec)
	if err := rec.UpdateLogFile(info); err != nil {
		t.Fatalf("UpdateLogFile() error = %v, want the audit fallback to stay best effort", err)
	}
	traceID := traceIDForRecording(t, st, info)

	published := bus.publishedEvents()
	if len(published) != 1 || published[0].topic != queue.EventMaskAudit {
		t.Fatalf("publish attempts = %+v, want one attempted mask.audit publish", published)
	}
	assertMaskAuditRow(t, st, traceID, maskAuditTestOriginal, maskAuditTestStandIn)
	if stats := rec.FinalizeStats(); stats.AuditInline != 1 {
		t.Errorf("audit inline writes = %d, want 1 (fallback through the audit queue)", stats.AuditInline)
	}
}

// TestUpdateLogFileWithoutEventBusUsesInProcessAuditQueue pins the unchanged
// default: with no event bus configured, finalising writes the audit row and
// its notification through the existing in-process audit queue.
func TestUpdateLogFileWithoutEventBusUsesInProcessAuditQueue(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()

	rec := New(dir, false, st)
	info := prepareMaskAuditRecording(t, rec)
	if err := rec.UpdateLogFile(info); err != nil {
		t.Fatalf("UpdateLogFile() error = %v", err)
	}
	traceID := traceIDForRecording(t, st, info)

	assertMaskAuditRow(t, st, traceID, maskAuditTestOriginal, maskAuditTestStandIn)
	if stats := rec.FinalizeStats(); stats.AuditInline != 1 {
		t.Errorf("audit inline writes = %d, want 1 through the audit queue", stats.AuditInline)
	}
	sysEvent, err := st.GetSystemEventByFingerprint("secretmask:rule:test_secret")
	if err != nil {
		t.Fatalf("GetSystemEventByFingerprint() error = %v", err)
	}
	if sysEvent.TraceID != traceID {
		t.Errorf("system event trace = %q, want %q", sysEvent.TraceID, traceID)
	}
}

// TestHandleMaskAuditEventErrorClassification pins the retry contract: a bad
// envelope is terminal so it cannot poison the consumer, while a transient
// database failure returns a retryable error.
func TestHandleMaskAuditEventErrorClassification(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	rec := New(dir, false, st)

	malformed := []queue.Event{
		{Kind: "mask.audit", Payload: []byte("{not-json")},
		{Kind: "mask.audit", Payload: []byte(`{"trace_id":"  ","records":[{"original":"x"}]}`)},
		{Kind: "cassette.recorded", Payload: []byte(`{"trace_id":"trace-1","records":[{"original":"x"}]}`)},
	}
	for i, event := range malformed {
		if err := rec.HandleMaskAuditEvent(context.Background(), event); err == nil || !queue.IsTerminal(err) {
			t.Errorf("malformed event %d: error = %v, want a terminal error", i, err)
		}
	}

	validPayload, err := json.Marshal(queue.MaskAuditEvent{
		TraceID: "trace-retryable",
		Records: []queue.MaskAuditRecord{{Rule: "test.retry", Original: "secret", StandIn: "fake"}},
	})
	if err != nil {
		t.Fatalf("json.Marshal() error = %v", err)
	}
	validEvent := queue.Event{Kind: "mask.audit", Payload: validPayload}

	// Close the store to simulate a transient database outage: the handler must
	// surface a non-terminal error so the broker redelivers the event.
	if err := st.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	err = rec.HandleMaskAuditEvent(context.Background(), validEvent)
	if err == nil {
		t.Fatal("HandleMaskAuditEvent() error = nil after store close, want a retryable error")
	}
	if queue.IsTerminal(err) {
		t.Fatalf("HandleMaskAuditEvent() error = %v, want a retryable non-terminal error", err)
	}
}
