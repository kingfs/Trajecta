package monitor

import (
	"net/http"

	"github.com/kingfs/Trajecta/internal/app/query"
	"github.com/kingfs/Trajecta/internal/store"
	"github.com/kingfs/Trajecta/internal/transport/httpmonitor"
)

// The legacy list handlers were removed with the ?legacy=1 read fallback.
// These helpers mount the production transport/read-model path directly so the
// handler-level tests continue to exercise the real GET/JSON contract without
// keeping a second read implementation in production code.

func traceListReadHandler(st *store.Store) http.HandlerFunc {
	reads := query.NewListReadService(query.ListReadOptions{Store: st, Location: DisplayLocation})
	return httpmonitor.NewTraceListHandler(reads, nil)
}

func sessionListReadHandler(st *store.Store) http.HandlerFunc {
	reads := query.NewListReadService(query.ListReadOptions{Store: st, Location: DisplayLocation})
	return httpmonitor.NewSessionListHandler(reads, nil)
}

func modelListReadHandler(st *store.Store) http.HandlerFunc {
	reads := query.NewListReadService(query.ListReadOptions{Store: st, Location: DisplayLocation})
	return httpmonitor.NewModelListHandler(reads, nil)
}

func channelListReadHandler(st *store.Store) http.HandlerFunc {
	reads := query.NewListReadService(query.ListReadOptions{Store: st, Location: DisplayLocation})
	return httpmonitor.NewChannelListHandler(reads, nil)
}
