package monitor

import (
	"github.com/kingfs/Trajecta/internal/app/query"
	"github.com/kingfs/Trajecta/internal/router"
	"github.com/kingfs/Trajecta/internal/store"
	"github.com/kingfs/Trajecta/pkg/observe"
	"github.com/kingfs/Trajecta/pkg/recordfile"
)

// The trace read model and its view types now live in internal/app/query.
// These aliases keep the Monitor's other endpoints, its tests and the P-01
// golden on the same types without maintaining a second definition.
type (
	traceListItem             = query.TraceListItem
	traceAuditView            = query.TraceAuditView
	detailResponse            = query.DetailResponse
	rawDetailResponse         = query.RawDetailResponse
	observationDetailResponse = query.ObservationDetailResponse
	observationUsageView      = query.ObservationUsageView
	observationTimingsView    = query.ObservationTimingsView
	observationNodeView       = query.ObservationNodeView
	recordHeaderView          = query.RecordHeaderView
	performanceResponse       = query.PerformanceResponse
	performanceView           = query.PerformanceView
	healthThresholdView       = query.HealthThresholdView
	upstreamPerf              = query.UpstreamPerf
	projectView               = query.ProjectView
	ParsedData                = query.ParsedData
	ChatMessage               = query.ChatMessage
	ContentBlock              = query.ContentBlock
	ToolCall                  = query.ToolCall
	RequestTool               = query.RequestTool
)

// tracePreviewRunes is kept as the local name used by the Monitor's tests and
// the preview helpers; the value and behaviour live in the read model.
const tracePreviewRunes = query.TracePreviewRunes

func traceListItemFromEntry(entry store.LogEntry) traceListItem {
	return query.TraceListItemFromEntry(entry)
}

// ParseLogFile keeps the Monitor's historical parser entry point available for
// callers outside this package; the implementation is the read model's parser.
func ParseLogFile(content []byte) (*ParsedData, error) {
	return query.ParseLogFile(content)
}

func traceListItemsFromEntries(entries []store.LogEntry) []traceListItem {
	return query.TraceListItemsFromEntries(entries)
}

func buildTracePerformance(entry store.LogEntry) performanceView {
	return query.BuildTracePerformance(entry)
}

func buildAggregatePerformance(traces []traceListItem) performanceView {
	return query.BuildAggregatePerformance(traces)
}

func attachTraceAudit(st *store.Store, lists ...[]traceListItem) error {
	return query.AttachTraceAudit(st, lists...)
}

func attachTracePreviews(items []traceListItem) {
	query.AttachTracePreviews(items)
}

func firstNonEmpty(values ...string) string {
	return query.FirstNonEmpty(values...)
}

func fillHeaderFromIndex(header *recordHeaderView, index recordfile.RecordHeader) {
	query.FillHeaderFromIndex(header, index)
}

func observationUsageViewFor(observation observe.TraceObservation, entry store.LogEntry) *observationUsageView {
	return query.ObservationUsageViewFor(observation, entry)
}

func observationTimingsViewFor(observation observe.TraceObservation, entry store.LogEntry) *observationTimingsView {
	return query.ObservationTimingsViewFor(observation, entry)
}

func toHealthThresholdView(thresholds router.HealthThresholds) healthThresholdView {
	return query.ToHealthThresholdView(thresholds)
}
