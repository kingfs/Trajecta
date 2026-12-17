package query

import (
	"sort"
	"strings"

	"github.com/kingfs/Trajecta/internal/store"
)

// TraceListItemsFromEntries converts indexed rows to the shared list view.
func TraceListItemsFromEntries(entries []store.LogEntry) []TraceListItem {
	out := make([]TraceListItem, 0, len(entries))
	for _, entry := range entries {
		out = append(out, TraceListItemFromEntry(entry))
	}
	return out
}

// TraceListItemFromEntry builds one list row from the index entry. The row's
// audit and preview fields are attached later in one grouped pass.
func TraceListItemFromEntry(entry store.LogEntry) TraceListItem {
	return TraceListItem{
		ID:                      entry.ID,
		SessionID:               entry.SessionID,
		SessionSource:           entry.SessionSource,
		RecordedAt:              entry.Header.Meta.Time,
		Model:                   entry.Header.Meta.Model,
		Provider:                entry.Header.Meta.Provider,
		SelectedUpstream:        entry.Header.Meta.SelectedUpstreamID,
		SelectedPreset:          entry.Header.Meta.SelectedUpstreamProviderPreset,
		ClientHarness:           entry.Header.Meta.ClientHarness,
		ClientHarnessName:       entry.Header.Meta.ClientHarnessName,
		ClientHarnessVersion:    entry.Header.Meta.ClientHarnessVersion,
		ClientHarnessKind:       entry.Header.Meta.ClientHarnessKind,
		ClientHarnessConfidence: entry.Header.Meta.ClientHarnessConfidence,
		ClientHarnessTags:       entry.Header.Meta.ClientHarnessTags,
		Operation:               entry.Header.Meta.Operation,
		Endpoint:                entry.Header.Meta.Endpoint,
		Method:                  entry.Header.Meta.Method,
		URL:                     entry.Header.Meta.URL,
		StatusCode:              entry.Header.Meta.StatusCode,
		DurationMs:              entry.Header.Meta.DurationMs,
		TTFTMs:                  entry.Header.Meta.TTFTMs,
		TotalTokens:             entry.Header.Usage.TotalTokens,
		PromptTokens:            entry.Header.Usage.PromptTokens,
		CompletionTokens:        entry.Header.Usage.CompletionTokens,
		CachedTokens:            CachedTokens(entry),
		IsStream:                entry.Header.Layout.IsStream,
		Error:                   entry.Header.Meta.Error,
		RequestAuditID:          entry.Header.Meta.RequestAuditID,
		ResponseID:              entry.Header.Meta.ResponseID,
		ExchangeID:              entry.Header.Meta.ExchangeID,
		ExchangeKind:            entry.Header.Meta.ExchangeKind,
		ExchangeRole:            entry.Header.Meta.ExchangeRole,
		ParentExchangeID:        entry.Header.Meta.ParentExchangeID,
		SequenceIndex:           entry.Header.Meta.SequenceIndex,
		Observation:             ObservationListViewFromStore(entry.Observation),
		LogPath:                 entry.LogPath,
	}
}

// ObservationListViewFromStore maps the indexed observation metadata to the row
// badge. An empty status is the unparsed default, not a missing field.
func ObservationListViewFromStore(meta store.ObservationMetadata) ObservationListView {
	status := strings.TrimSpace(meta.Status)
	if status == "" {
		status = "unparsed"
	}
	return ObservationListView{
		Status:        status,
		Parser:        meta.Parser,
		ParserVersion: meta.ParserVersion,
		UpdatedAt:     meta.UpdatedAt,
	}
}

// BuildTracePerformance builds the single-request performance block of the
// trace detail. It is derived from the same row the list shows so the two views
// cannot disagree.
func BuildTracePerformance(entry store.LogEntry) PerformanceView {
	item := TraceListItemFromEntry(entry)
	success := 0
	failed := 0
	if item.StatusCode >= 200 && item.StatusCode < 300 && strings.TrimSpace(item.Error) == "" {
		success = 1
	} else {
		failed = 1
	}
	return PerformanceView{
		RequestCount:       1,
		SuccessRequest:     success,
		FailedRequest:      failed,
		SuccessRate:        float64(success),
		DurationMs:         item.DurationMs,
		TTFTMs:             item.TTFTMs,
		TokensPerSec:       TokensPerSec(item.TotalTokens, item.DurationMs),
		TotalTokens:        item.TotalTokens,
		PromptTokens:       item.PromptTokens,
		CompletionTokens:   item.CompletionTokens,
		CachedTokens:       item.CachedTokens,
		CacheRatio:         CacheRatio(item.CachedTokens, item.PromptTokens),
		StatusCode:         item.StatusCode,
		ProviderError:      item.Error,
		IsStream:           item.IsStream,
		SelectedUpstreamID: entry.Header.Meta.SelectedUpstreamID,
		RoutingPolicy:      entry.Header.Meta.RoutingPolicy,
		RoutingFallback:    entry.Header.Meta.RoutingCandidateCount > 1,
	}
}

// BuildAggregatePerformance aggregates a page of rows into one performance
// block. It deliberately sorts the grouped rows deterministically.
func BuildAggregatePerformance(traces []TraceListItem) PerformanceView {
	perf := PerformanceView{RequestCount: len(traces)}
	models := map[string]*perfAccumulator{}
	endpoints := map[string]*perfAccumulator{}
	for _, trace := range traces {
		addTraceToPerformance(&perf, trace)
		addTraceToAccumulator(models, firstNonEmpty(trace.Model, "unknown-model"), trace)
		addTraceToAccumulator(endpoints, firstNonEmpty(trace.Endpoint, trace.Operation, trace.URL, "unknown-endpoint"), trace)
	}
	finalizePerformance(&perf)
	perf.ByModel = perfCountItems(models)
	perf.ByEndpoint = perfCountItems(endpoints)
	return perf
}

type perfAccumulator struct {
	count        int
	success      int
	totalTokens  int
	totalTTFT    int64
	totalLatency int64
}

func addTraceToPerformance(perf *PerformanceView, trace TraceListItem) {
	perf.DurationMs += trace.DurationMs
	perf.TTFTMs += trace.TTFTMs
	perf.TotalTokens += trace.TotalTokens
	perf.PromptTokens += trace.PromptTokens
	perf.CompletionTokens += trace.CompletionTokens
	perf.CachedTokens += trace.CachedTokens
	if trace.StatusCode >= 200 && trace.StatusCode < 300 && strings.TrimSpace(trace.Error) == "" {
		perf.SuccessRequest++
	} else {
		perf.FailedRequest++
	}
}

func finalizePerformance(perf *PerformanceView) {
	totalDuration := perf.DurationMs
	if perf.RequestCount > 0 {
		perf.SuccessRate = float64(perf.SuccessRequest) / float64(perf.RequestCount)
		perf.DurationMs = perf.DurationMs / int64(perf.RequestCount)
		perf.TTFTMs = perf.TTFTMs / int64(perf.RequestCount)
	}
	perf.TokensPerSec = TokensPerSec(perf.TotalTokens, totalDuration)
	perf.CacheRatio = CacheRatio(perf.CachedTokens, perf.PromptTokens)
}

func addTraceToAccumulator(items map[string]*perfAccumulator, key string, trace TraceListItem) {
	acc := items[key]
	if acc == nil {
		acc = &perfAccumulator{}
		items[key] = acc
	}
	acc.count++
	acc.totalTokens += trace.TotalTokens
	acc.totalTTFT += trace.TTFTMs
	acc.totalLatency += trace.DurationMs
	if trace.StatusCode >= 200 && trace.StatusCode < 300 && strings.TrimSpace(trace.Error) == "" {
		acc.success++
	}
}

func perfCountItems(items map[string]*perfAccumulator) []PerfCountItem {
	out := make([]PerfCountItem, 0, len(items))
	for label, acc := range items {
		item := PerfCountItem{Label: label, Count: acc.count, TotalTokens: acc.totalTokens}
		if acc.count > 0 {
			item.AvgDuration = acc.totalLatency / int64(acc.count)
			item.AvgTTFT = acc.totalTTFT / int64(acc.count)
			item.SuccessRate = float64(acc.success) / float64(acc.count)
			item.TokensPerSec = TokensPerSec(acc.totalTokens, acc.totalLatency)
		}
		out = append(out, item)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Label < out[j].Label
	})
	return out
}

// TokensPerSec is the list/detail throughput metric.
func TokensPerSec(tokens int, durationMs int64) float64 {
	if tokens <= 0 || durationMs <= 0 {
		return 0
	}
	return float64(tokens) * 1000 / float64(durationMs)
}

// CacheRatio is the cached-prompt share of the prompt tokens.
func CacheRatio(cached int, prompt int) float64 {
	if cached <= 0 || prompt <= 0 {
		return 0
	}
	return float64(cached) / float64(prompt)
}

// CachedTokens extracts the cached prompt count from the indexed usage.
func CachedTokens(entry store.LogEntry) int {
	if entry.Header.Usage.PromptTokenDetails == nil {
		return 0
	}
	return entry.Header.Usage.PromptTokenDetails.CachedTokens
}
