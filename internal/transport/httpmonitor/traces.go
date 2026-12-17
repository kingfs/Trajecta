// Package httpmonitor is the thin HTTP layer over internal/app/query. It owns
// route matching, status/message mapping and JSON serialization; it never
// reads cassettes or queries the store itself.
package httpmonitor

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/kingfs/Trajecta/internal/app/query"
	auditpkg "github.com/kingfs/Trajecta/internal/audit"
	"github.com/kingfs/Trajecta/internal/platform/httpx"
)

// TraceReader is the narrow read-model port the trace handlers need. The
// process wires the app/query implementation; tests use a fake.
type TraceReader interface {
	TraceDetail(ctx context.Context, traceID string) (*query.DetailResponse, error)
	TraceRaw(ctx context.Context, traceID string) (*query.RawTrace, error)
	TraceObservation(ctx context.Context, traceID string, opts query.ObservationOptions) (*query.ObservationDetailResponse, error)
	InspectTraceXIR(ctx context.Context, traceID string) (*query.TraceXIR, error)
}

// NewTraceAPIHandler serves the four streaming trace read routes and delegates
// every other /api/traces/{id}/... path to fallback, which the Monitor keeps
// for the endpoints outside this task (trajectory, session-steps, findings,
// resources, download, reparse actions, ...).
//
// The route matching mirrors the dispatcher this replaced: the GET-only detail,
// raw, observation and xir paths are claimed here; a non-GET method or any other
// subpath falls through unchanged.
func NewTraceAPIHandler(reads TraceReader, fallback http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if reads != nil && r.Method == http.MethodGet {
			path := strings.TrimPrefix(httpx.CleanPath(r.URL.Path), "/api/traces/")
			path = strings.Trim(path, "/")
			if path != "" {
				parts := strings.Split(path, "/")
				traceID := parts[0]
				switch {
				case len(parts) == 1:
					handleTraceDetail(w, r, reads, traceID)
					return
				case len(parts) == 2 && parts[1] == "raw":
					handleTraceRaw(w, r, reads, traceID)
					return
				case len(parts) == 2 && parts[1] == "observation":
					handleTraceObservation(w, r, reads, traceID)
					return
				case len(parts) == 2 && parts[1] == "xir":
					handleTraceXIR(w, r, reads, traceID)
					return
				}
			}
		}
		if fallback != nil {
			fallback(w, r)
			return
		}
		http.NotFound(w, r)
	}
}

func handleTraceDetail(w http.ResponseWriter, r *http.Request, reads TraceReader, traceID string) {
	detail, err := reads.TraceDetail(r.Context(), traceID)
	if err != nil {
		writeTraceReadError(w, err)
		return
	}
	writeTraceDetailStream(w, detail)
}

func handleTraceRaw(w http.ResponseWriter, r *http.Request, reads TraceReader, traceID string) {
	raw, err := reads.TraceRaw(r.Context(), traceID)
	if err != nil {
		writeTraceReadError(w, err)
		return
	}
	defer raw.Close()
	writeTraceRawStream(w, raw)
}

func handleTraceObservation(w http.ResponseWriter, r *http.Request, reads TraceReader, traceID string) {
	includeNodes, includeTrees := true, true
	switch strings.ToLower(strings.TrimSpace(r.URL.Query().Get("view"))) {
	case "flat", "nodes":
		includeTrees = false
	case "trees":
		includeNodes = false
	}
	compact := parseBoolQuery(r.URL.Query().Get("compact"), false)
	payload, err := reads.TraceObservation(r.Context(), traceID, query.ObservationOptions{
		IncludeNodes: includeNodes,
		IncludeTrees: includeTrees,
		Compact:      compact,
	})
	if err != nil {
		writeTraceReadError(w, err)
		return
	}
	writeObservationStream(w, payload, includeNodes, includeTrees)
}

func handleTraceXIR(w http.ResponseWriter, r *http.Request, reads TraceReader, traceID string) {
	xir, err := reads.InspectTraceXIR(r.Context(), traceID)
	if err != nil {
		writeTraceReadError(w, err)
		return
	}
	writeTraceXIRStream(w, xir.ID, xir.Result)
}

func parseBoolQuery(value string, fallback bool) bool {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	parsed, err := strconv.ParseBool(value)
	if err != nil {
		return fallback
	}
	return parsed
}

// writeTraceReadError maps the read model's sentinels to the Monitor's
// established status/message pairs. Any other error keeps its own message and
// the 500 status the old handlers used.
func writeTraceReadError(w http.ResponseWriter, err error) {
	status := http.StatusInternalServerError
	message := err.Error()
	switch {
	case errors.Is(err, query.ErrTraceNotFound):
		status, message = http.StatusNotFound, "trace not found"
	case errors.Is(err, query.ErrCassetteNotFound):
		status, message = http.StatusNotFound, "file not found"
	case errors.Is(err, query.ErrCassetteUnreadable):
		status, message = http.StatusInternalServerError, "parse error: trace cassette is unreadable"
	case errors.Is(err, query.ErrObservationCassetteNotFound):
		status, message = http.StatusNotFound, "trace cassette not found"
	case errors.Is(err, query.ErrTraceXIRUnreadable):
		status, message = http.StatusInternalServerError, "trace cassette is unreadable"
	case errors.Is(err, auditpkg.ErrUnsupportedProtocol):
		status, message = http.StatusUnprocessableEntity, err.Error()
	}
	WriteJSON(w, status, map[string]string{"error": message})
}
