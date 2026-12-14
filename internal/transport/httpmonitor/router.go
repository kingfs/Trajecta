package httpmonitor

import "net/http"

// Deps is everything the transport needs from the process. Providers are
// implemented in cmd/server over app/query; the transport never imports the
// store or the Monitor (Task 1.37).
type Deps struct {
	Traces   TraceListProvider
	Trace    TraceDetailProvider
	Sessions SessionListProvider
	Models   ModelListProvider
	Channels ChannelListProvider
	Legacy   LegacyHandlers
	Register func(mux *http.ServeMux)
}

// LegacyHandlers keeps the pre-transport implementations reachable behind
// ?legacy=1 for one release.
type LegacyHandlers struct {
	TraceList   http.HandlerFunc
	TraceDetail http.HandlerFunc
	SessionList http.HandlerFunc
	ModelList   http.HandlerFunc
	ChannelList http.HandlerFunc
}

// Register mounts the read routes the transport owns. Detail keeps the existing
// handler (Task 1.15); the list is the new read model.
func Register(mux *http.ServeMux, deps Deps) {
	if deps.Traces != nil {
		mux.Handle("GET /api/traces", NewTraceListHandler(deps.Traces, deps.Legacy.TraceList))
	}
	if deps.Channels != nil {
		mux.Handle("GET /api/channels", NewChannelListHandler(deps.Channels, deps.Legacy.ChannelList))
	}
	if deps.Models != nil {
		mux.Handle("GET /api/models", NewModelListHandler(deps.Models, deps.Legacy.ModelList))
	}
	if deps.Sessions != nil {
		mux.Handle("GET /api/sessions", NewSessionListHandler(deps.Sessions, deps.Legacy.SessionList))
	}
	if deps.Trace != nil {
		mux.Handle("GET /api/traces/{id}", NewTraceDetailHandler(deps.Trace, deps.Legacy.TraceDetail))
	}
	if deps.Register != nil {
		deps.Register(mux)
	}
}
