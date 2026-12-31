package httpmonitor

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"github.com/kingfs/Trajecta/internal/app/query"
)

// List page-size bounds mirror internal/monitor's contract, which is also
// advertised by the MCP tool surface.
const (
	defaultListPageSize = 50
	maxListPageSize     = 200
)

// ListReader is the narrow read-model port behind the four list routes. The
// process wires the app/query implementation (ListReadService); tests use a
// fake. The transport never queries the store itself.
type ListReader interface {
	TraceList(ctx context.Context, values url.Values, page, pageSize int) (query.TraceListLegacyResponse, error)
	SessionList(ctx context.Context, values url.Values, page, pageSize int) (query.SessionListLegacyResponse, error)
	ChannelList(ctx context.Context, window string, includeUsage bool) (query.ChannelListLegacyResponse, error)
	ModelList(ctx context.Context, window, q string) (query.ModelListLegacyResponse, error)
}

// NewTraceListHandler serves GET /api/traces. legacy, when non-nil, handles
// every non-GET method; GET always goes through the read model, and a stale
// ?legacy=1 query parameter is just an ignored filter.
func NewTraceListHandler(reads ListReader, legacy http.HandlerFunc) http.HandlerFunc {
	return listRouteHandler(reads, legacy, func(w http.ResponseWriter, r *http.Request, reads ListReader) {
		page := parseIntListQuery(r.URL.Query().Get("page"), 1)
		pageSize := parseListPageSize(r.URL.Query().Get("page_size"))
		payload, err := reads.TraceList(r.Context(), r.URL.Query(), page, pageSize)
		if err != nil {
			writeTraceListError(w, err)
			return
		}
		WriteJSON(w, http.StatusOK, payload)
	})
}

// NewSessionListHandler serves GET /api/sessions; legacy keeps non-GET methods
// on the old Monitor handler.
func NewSessionListHandler(reads ListReader, legacy http.HandlerFunc) http.HandlerFunc {
	return listRouteHandler(reads, legacy, func(w http.ResponseWriter, r *http.Request, reads ListReader) {
		page := parseIntListQuery(r.URL.Query().Get("page"), 1)
		pageSize := parseListPageSize(r.URL.Query().Get("page_size"))
		payload, err := reads.SessionList(r.Context(), r.URL.Query(), page, pageSize)
		if err != nil {
			writeSessionListError(w, err)
			return
		}
		WriteJSON(w, http.StatusOK, payload)
	})
}

// NewChannelListHandler serves the GET side of /api/channels. Writes stay on
// the Monitor's legacy handler.
func NewChannelListHandler(reads ListReader, legacy http.HandlerFunc) http.HandlerFunc {
	return listRouteHandler(reads, legacy, func(w http.ResponseWriter, r *http.Request, reads ListReader) {
		payload, err := reads.ChannelList(r.Context(), r.URL.Query().Get("window"), query.ParseIncludeUsage(r.URL.Query()))
		if err != nil {
			writeChannelListError(w, err)
			return
		}
		WriteJSON(w, http.StatusOK, payload)
	})
}

// NewModelListHandler serves GET /api/models; the /api/models/{model} detail
// route is deliberately not claimed here.
func NewModelListHandler(reads ListReader, legacy http.HandlerFunc) http.HandlerFunc {
	return listRouteHandler(reads, legacy, func(w http.ResponseWriter, r *http.Request, reads ListReader) {
		payload, err := reads.ModelList(r.Context(), r.URL.Query().Get("window"), r.URL.Query().Get("q"))
		if err != nil {
			writeModelListError(w, err)
			return
		}
		WriteJSON(w, http.StatusOK, payload)
	})
}

// listRouteHandler claims only the GET list request. Any other method (such as
// the POST that creates a channel) goes to the fallback, which is the old
// handler with its original status/JSON contract. The retired ?legacy=1 read
// fallback is deliberately not honoured: a GET carrying it is answered by the
// read model like any other list request.
func listRouteHandler(reads ListReader, legacy http.HandlerFunc, handle func(http.ResponseWriter, *http.Request, ListReader)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if reads == nil || r.Method != http.MethodGet {
			if legacy != nil {
				legacy(w, r)
				return
			}
			http.NotFound(w, r)
			return
		}
		handle(w, r, reads)
	}
}

func writeTraceListError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, query.ErrInvalidCursor), errors.Is(err, query.ErrCursorOffsetConflict):
		WriteJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
	case errors.Is(err, query.ErrStoreNotConfigured):
		WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "store not configured"})
	default:
		WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
	}
}

func writeSessionListError(w http.ResponseWriter, err error) {
	if errors.Is(err, query.ErrStoreNotConfigured) {
		WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "store not configured"})
		return
	}
	WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
}

func writeChannelListError(w http.ResponseWriter, err error) {
	WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
}

func writeModelListError(w http.ResponseWriter, err error) {
	WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
}

func parseListPageSize(raw string) int {
	size := parseIntListQuery(raw, defaultListPageSize)
	if size < 1 {
		return defaultListPageSize
	}
	if size > maxListPageSize {
		return maxListPageSize
	}
	return size
}

func parseIntListQuery(raw string, fallback int) int {
	if raw == "" {
		return fallback
	}
	value, err := strconv.Atoi(raw)
	if err != nil {
		return fallback
	}
	return value
}
