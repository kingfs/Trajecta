// Trace filter options for GET /api/traces/filter-options.
//
// The read model resolves the traffic window in the display timezone (the same
// parser the trace list uses), maps channel ids to configured channel names and
// shapes the store's raw facet counts into the non-null JSON arrays the traffic
// filters consume.

package query

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/kingfs/Trajecta/internal/store"
)

// TraceFilterOption is one selectable value of a traffic filter facet.
type TraceFilterOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
	Count int    `json:"count"`
}

// TraceFilterOptions is the payload of GET /api/traces/filter-options. Every
// list is non-null; an empty window yields empty arrays.
type TraceFilterOptions struct {
	Window       string              `json:"window"`
	Channels     []TraceFilterOption `json:"channels"`
	Models       []TraceFilterOption `json:"models"`
	Providers    []TraceFilterOption `json:"providers"`
	Harnesses    []TraceFilterOption `json:"harnesses"`
	Observations []TraceFilterOption `json:"observations"`
}

// traceFilterObservationOrder is the fixed presentation order of observation
// statuses. It mirrors the store's closed vocabulary; counts above zero only.
var traceFilterObservationOrder = []string{
	"unparsed",
	"parsed",
	"failed",
	"queued",
	"running",
	"unsupported",
}

// LoadTraceFilterOptions builds the filter-options payload for one traffic
// window. An omitted or empty window means all recorded traffic (window "all"),
// matching GET /api/traces; every other value uses trafficListWindowFor so the
// options cover exactly the rows the list will return for that window.
func LoadTraceFilterOptions(ctx context.Context, st *store.Store, window string, loc *time.Location) (TraceFilterOptions, error) {
	options := TraceFilterOptions{
		Window:       "all",
		Channels:     []TraceFilterOption{},
		Models:       []TraceFilterOption{},
		Providers:    []TraceFilterOption{},
		Harnesses:    []TraceFilterOption{},
		Observations: []TraceFilterOption{},
	}
	if st == nil {
		return TraceFilterOptions{}, ErrStoreNotConfigured
	}

	var since time.Time
	if raw := strings.TrimSpace(window); raw != "" {
		options.Window, since = trafficListWindowFor(raw, loc)
	}

	counts, err := st.TraceFilterFacetCounts(since)
	if err != nil {
		return TraceFilterOptions{}, err
	}

	// Labels only need channel names, so read the metadata projection: a
	// channel whose secret cannot be decrypted still has a usable name and must
	// not take the whole filter menu down.
	channels, err := st.ListChannelConfigMetadata()
	if err != nil {
		return TraceFilterOptions{}, err
	}
	channelLabels := make(map[string]string, len(channels))
	for _, channel := range channels {
		if id := strings.TrimSpace(channel.ID); id != "" {
			channelLabels[id] = strings.TrimSpace(channel.Name)
		}
	}

	options.Channels = traceFilterOptionsFromFacets(counts.Channels, func(facet store.TraceFilterFacetValue) string {
		return channelLabels[facet.Value]
	})
	options.Models = traceFilterOptionsFromFacets(counts.Models, nil)
	options.Providers = traceFilterOptionsFromFacets(counts.Providers, nil)
	options.Harnesses = traceFilterOptionsFromFacets(counts.Harnesses, nil)
	options.Observations = traceFilterObservationOptions(counts.Observations)
	return options, nil
}

// TraceFilterOptions answers GET /api/traces/filter-options for the ListReadService.
func (s *ListReadService) TraceFilterOptions(ctx context.Context, window string) (TraceFilterOptions, error) {
	if s == nil || s.store == nil {
		return TraceFilterOptions{}, ErrStoreNotConfigured
	}
	return LoadTraceFilterOptions(ctx, s.store, window, s.displayLocation())
}

// traceFilterOptionsFromFacets converts raw store facet counts into sorted,
// non-null options. The optional labelFor callback supplies a resolved label
// (channel names); otherwise the facet's own label candidate is used, then the
// value itself.
func traceFilterOptionsFromFacets(facets []store.TraceFilterFacetValue, labelFor func(store.TraceFilterFacetValue) string) []TraceFilterOption {
	out := make([]TraceFilterOption, 0, len(facets))
	for _, facet := range facets {
		if strings.TrimSpace(facet.Value) == "" || facet.Count <= 0 {
			continue
		}
		label := ""
		if labelFor != nil {
			label = strings.TrimSpace(labelFor(facet))
		}
		if label == "" {
			label = strings.TrimSpace(facet.Label)
		}
		if label == "" {
			label = facet.Value
		}
		out = append(out, TraceFilterOption{
			Value: facet.Value,
			Label: label,
			Count: facet.Count,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Value < out[j].Value
	})
	return out
}

// traceFilterObservationOptions projects the store status counts onto the
// fixed vocabulary order, dropping zero counts.
func traceFilterObservationOptions(facets []store.TraceFilterFacetValue) []TraceFilterOption {
	byStatus := make(map[string]store.TraceFilterFacetValue, len(facets))
	for _, facet := range facets {
		status := strings.ToLower(strings.TrimSpace(facet.Value))
		if status == "" || facet.Count <= 0 {
			continue
		}
		byStatus[status] = facet
	}
	out := make([]TraceFilterOption, 0, len(traceFilterObservationOrder))
	for _, status := range traceFilterObservationOrder {
		facet, ok := byStatus[status]
		if !ok || facet.Count <= 0 {
			continue
		}
		label := strings.TrimSpace(facet.Label)
		if label == "" {
			label = status
		}
		out = append(out, TraceFilterOption{
			Value: status,
			Label: label,
			Count: facet.Count,
		})
	}
	return out
}
