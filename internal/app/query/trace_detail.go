package query

import (
	"context"
	"fmt"
	"strings"

	cassette "github.com/kingfs/Trajecta/internal/infra/cassette"
	responsesaudit "github.com/kingfs/Trajecta/internal/responses/audit"
	"github.com/kingfs/Trajecta/internal/router"
	"github.com/kingfs/Trajecta/internal/store"
	"github.com/kingfs/Trajecta/pkg/recordfile"
)

// TraceDetail builds the trace detail view. Only the request and response body
// sections are read; the rest of the cassette stays on disk, and the response
// is written by the transport one field at a time.
func (s *TraceReadService) TraceDetail(ctx context.Context, traceID string) (*DetailResponse, error) {
	entry, absPath, err := s.loadTrace(traceID)
	if err != nil {
		return nil, err
	}
	source, err := OpenTraceSource(absPath)
	if err != nil {
		return nil, err
	}
	prelude := source.Prelude()
	reqBody, err := source.ReadSection(ctx, cassette.SectionRequestBody)
	if err != nil {
		return nil, ErrCassetteUnreadable
	}
	resBody, err := source.ReadSection(ctx, cassette.SectionResponseBody)
	if err != nil {
		return nil, ErrCassetteUnreadable
	}
	parsed := ParseTraceSections(prelude, reqBody, resBody)

	resp := &DetailResponse{
		ID:          entry.ID,
		Messages:    parsed.ChatMessages,
		Tools:       parsed.RequestTools,
		AIContent:   parsed.AIContent,
		AIReasoning: parsed.AIReasoning,
		AIBlocks:    parsed.AIBlocks,
		ToolCalls:   parsed.ResponseToolCalls,
		Performance: BuildTracePerformance(entry),
		Header: RecordHeaderView{
			Version: parsed.Header.Version,
			Meta:    parsed.Header.Meta,
			Layout:  parsed.Header.Layout,
			Usage:   parsed.Header.Usage,
		},
	}
	// `trace.minimal_cassette` clears timing and usage from the prelude by
	// design, so the header read from the file would report 0 ms and no tokens
	// on exactly the deployments that record the most traffic. The index row is
	// the durable copy of the same header, and the 统计 tab already reads it:
	// without this the page says "0s" above a table that says "15m 6s".
	FillHeaderFromIndex(&resp.Header, entry.Header)
	if entry.SessionID != "" {
		resp.Session = &TraceSessionView{
			SessionID:     entry.SessionID,
			SessionSource: entry.SessionSource,
		}
	}
	if traceProject, ok, err := s.store.GetTraceProject(entry.ID); err != nil {
		return nil, fmt.Errorf("query trace project: %w", err)
	} else if ok {
		resp.Project = ProjectViewFromTrace(traceProject)
	}
	if health := SelectedUpstreamHealthView(s.router, entry.Header.Meta.SelectedUpstreamID); health != nil {
		resp.SelectedUpstreamHealth = health
	}
	if ref, ok, err := traceResponsesAuditReference(ctx, s.store, entry); err != nil {
		return nil, fmt.Errorf("query responses audit reference: %w", err)
	} else if ok {
		resp.ResponseID = ref.ResponseID
		resp.RequestAuditID = ref.RequestAuditID
		resp.ResponsesAudit = &TraceResponsesAuditRef{
			ResponseID:     ref.ResponseID,
			RequestAuditID: ref.RequestAuditID,
		}
	}
	childrenByTrace, err := s.store.ListChildExchangesForEntries([]store.LogEntry{entry})
	if err != nil {
		return nil, fmt.Errorf("query child exchanges: %w", err)
	}
	for _, child := range childrenByTrace[entry.ID] {
		resp.UpstreamCalls = append(resp.UpstreamCalls, TraceListItemFromEntry(child))
	}
	// Include the parent in the same grouped tally as its upstream calls, so the
	// detail page's audit tab and the list tag read the same numbers.
	selfAudit := []TraceListItem{{ID: entry.ID}}
	if err := AttachTraceAudit(s.store, resp.UpstreamCalls, selfAudit); err != nil {
		return nil, fmt.Errorf("query trace audit: %w", err)
	}
	resp.Audit = selfAudit[0].Audit
	if resourceCount, err := s.store.CountTraceResources(entry.ID); err != nil {
		return nil, fmt.Errorf("query trace resources: %w", err)
	} else {
		resp.Resources = resourceCount
	}
	AttachTracePreviews(resp.UpstreamCalls)
	resp.Events = buildTimelineEventViews(parsed)
	return resp, nil
}

func traceResponsesAuditReference(ctx context.Context, st *store.Store, entry store.LogEntry) (responsesaudit.RequestAuditReference, bool, error) {
	if st == nil || st.EntClient() == nil {
		return responsesaudit.RequestAuditReference{}, false, nil
	}
	query := responsesaudit.NewQueryService(st.EntClient())
	seen := map[string]struct{}{}
	for _, candidate := range []string{entry.ID, entry.Header.Meta.RequestID} {
		candidate = strings.TrimSpace(candidate)
		if candidate == "" {
			continue
		}
		if _, ok := seen[candidate]; ok {
			continue
		}
		seen[candidate] = struct{}{}
		ref, ok, err := query.FindRequestAuditReferenceByTraceID(ctx, candidate)
		if err != nil || ok {
			return ref, ok, err
		}
	}
	return responsesaudit.RequestAuditReference{}, false, nil
}

// FillHeaderFromIndex fills the header fields a minimal cassette dropped from
// the index row, leaving anything the file did carry alone.
func FillHeaderFromIndex(header *RecordHeaderView, index recordfile.RecordHeader) {
	if header == nil {
		return
	}
	if meta, ok := header.Meta.(recordfile.MetaData); ok {
		if meta.DurationMs == 0 {
			meta.DurationMs = index.Meta.DurationMs
		}
		if meta.TTFTMs == 0 {
			meta.TTFTMs = index.Meta.TTFTMs
		}
		if meta.Error == "" {
			meta.Error = index.Meta.Error
		}
		header.Meta = meta
	}
	if layout, ok := header.Layout.(recordfile.LayoutInfo); ok {
		if !layout.IsStream {
			layout.IsStream = index.Layout.IsStream
		}
		header.Layout = layout
	}
	if usage, ok := header.Usage.(recordfile.UsageInfo); ok {
		empty := usage.PromptTokens == 0 && usage.CompletionTokens == 0 && usage.TotalTokens == 0
		if empty {
			header.Usage = index.Usage
		}
	}
}

// ToHealthThresholdView converts the router's thresholds to the Monitor shape.
func ToHealthThresholdView(thresholds router.HealthThresholds) HealthThresholdView {
	return HealthThresholdView{
		TTFTDegradedRatio:   thresholds.TTFTDegradedRatio,
		ErrorRateDegraded:   thresholds.ErrorRateDegraded,
		TimeoutRateDegraded: thresholds.TimeoutRateDegraded,
		ErrorRateOpen:       thresholds.ErrorRateOpen,
		TimeoutRateOpen:     thresholds.TimeoutRateOpen,
		FailureThreshold:    thresholds.FailureThreshold,
		OpenWindow:          thresholds.OpenWindow.String(),
	}
}

// SelectedUpstreamHealthView returns the selected upstream's live snapshot, or
// nil when the router has no such target or no id was selected.
func SelectedUpstreamHealthView(rtr *router.Router, upstreamID string) *TraceUpstreamHealthView {
	if rtr == nil || strings.TrimSpace(upstreamID) == "" {
		return nil
	}
	thresholds := ToHealthThresholdView(rtr.HealthThresholds())
	for _, snapshot := range rtr.Snapshots() {
		if snapshot.ID != upstreamID {
			continue
		}
		return &TraceUpstreamHealthView{
			ID:                snapshot.ID,
			HealthState:       snapshot.HealthState,
			TTFTFastMs:        snapshot.TTFTFastMs,
			TTFTSlowMs:        snapshot.TTFTSlowMs,
			LatencyFastMs:     snapshot.LatencyFastMs,
			ErrorRate:         snapshot.ErrorRate,
			TimeoutRate:       snapshot.TimeoutRate,
			Inflight:          snapshot.Inflight,
			LastRefreshAt:     snapshot.LastRefreshAt,
			LastRefreshStatus: snapshot.LastRefreshStatus,
			HealthThresholds:  thresholds,
		}
	}
	return nil
}

// ProjectViewFromTrace converts the stored trace attribution to the view.
func ProjectViewFromTrace(item store.TraceProject) *ProjectView {
	view := &ProjectView{
		Root:          item.Root,
		RootKey:       item.RootKey,
		Source:        item.Source,
		MultipleRoots: item.MultipleRoots,
	}
	if item.Status == store.ProjectRejected {
		view.Status = string(store.ProjectRejected)
		view.Reason = item.Reason
		view.Evidence = item.Evidence
	}
	return view
}
