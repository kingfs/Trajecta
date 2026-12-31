package monitor

import (
	"bytes"
	"errors"
	"net/http"
	"strings"

	"github.com/kingfs/Trajecta/internal/channel"
	"github.com/kingfs/Trajecta/internal/config"
	"github.com/kingfs/Trajecta/internal/opaudit"
	"github.com/kingfs/Trajecta/internal/router"
	"github.com/kingfs/Trajecta/internal/store"
)

type configurationHandlerFactory func(*store.Store, *router.Router, *channel.Service) http.HandlerFunc

// Buffer the small JSON response until both persistence and runtime publication
// succeed. Existing handlers operate on the transaction, with reload deferred.
func configurationAPIHandler(st *store.Store, rtr *router.Router, svc *channel.Service, factory configurationHandlerFactory) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if rejectStructuralNonCanonicalWritePath(w, r) {
			return
		}
		if st == nil || r.Method == http.MethodGet || r.Method == http.MethodHead || strings.HasSuffix(r.URL.Path, "/validate") {
			factory(st, rtr, svc)(w, r)
			return
		}
		svc := effectiveChannelService(st, svc)
		response := &configurationResponse{header: make(http.Header)}
		rejected := errors.New("configuration request rejected")
		err := st.ConfigurationTransaction(r.Context(), func(tx *store.Store, commit func() error) error {
			txService := svc.WithStore(tx)
			factory(tx, nil, txService)(response, r)
			if response.status >= http.StatusBadRequest {
				return rejected
			}
			if err := txService.MarkConfigurationInitialized(); err != nil {
				return err
			}
			// Record the operation-audit success row inside the same transaction
			// as the configuration write: a commit always carries its evidence,
			// and a rolled-back request is recorded as a failure by the outer
			// middleware's short write instead.
			if err := opaudit.RecordSuccessInTx(r.Context(), opaudit.NewRecorder(st), tx); err != nil {
				return err
			}
			return reloadRouterWithCommit(rtr, tx, txService, commit)
		})
		if err != nil {
			// A handler may have staged a success summary before the transaction
			// rolled back or rejected; drop it so the middleware fallback failure
			// row cannot carry uncommitted values.
			opaudit.ClearChangeSummary(r.Context())
			if !errors.Is(err, rejected) {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "configuration not applied: " + err.Error()})
				return
			}
		}
		if err == nil {
			opaudit.MarkHandled(r.Context())
		}
		for key, values := range response.header {
			w.Header()[key] = values
		}
		if response.status != 0 {
			w.WriteHeader(response.status)
		}
		_, _ = w.Write(response.body.Bytes())
	}
}

type configurationResponse struct {
	header http.Header
	body   bytes.Buffer
	status int
}

func (w *configurationResponse) Header() http.Header { return w.header }
func (w *configurationResponse) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
}
func (w *configurationResponse) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.body.Write(p)
}

// reloadRouterWithCommit prepares the routing snapshot from txService and
// publishes it inside the commit callback, so the runtime only changes once the
// database commit succeeds. A nil router still validates the prepared snapshot
// the same way the Monitor does when it is constructed without one.
func reloadRouterWithCommit(rtr *router.Router, txStore *store.Store, txService *channel.Service, commit func() error) error {
	targets, err := runtimeTargetsTolerant(txService, txStore)
	if err != nil {
		return err
	}
	if rtr == nil {
		prepared, err := router.New(&config.Config{})
		if err != nil {
			return err
		}
		return prepared.ReloadWithCommit(targets, commit)
	}
	return rtr.ReloadWithCommit(targets, commit)
}

// runtimeTargetsTolerant builds the routing targets, falling back to a
// credential-tolerant read only when the normal load fails. Healthy
// configurations keep the single batch read; other failures still surface the
// original error because the fallback cannot succeed either.
func runtimeTargetsTolerant(channelService *channel.Service, st *store.Store) ([]config.UpstreamTargetConfig, error) {
	if channelService == nil && st != nil {
		channelService = channel.NewService(st)
	}
	if channelService == nil {
		return nil, errors.New("channel service not configured")
	}
	return channelService.RuntimeTargetsTolerant()
}

func channelListCreateAPIHandler(st *store.Store, rtr *router.Router, svc *channel.Service) http.HandlerFunc {
	return configurationAPIHandler(st, rtr, svc, channelListCreateAPIHandlerUncommitted)
}

func channelDetailAPIHandler(st *store.Store, rtr *router.Router, svc *channel.Service) http.HandlerFunc {
	wrapped := configurationAPIHandler(st, rtr, svc, channelDetailAPIHandlerUncommitted)
	return func(w http.ResponseWriter, r *http.Request) {
		if rejectStructuralNonCanonicalWritePath(w, r) {
			return
		}
		// Channel probe does network I/O outside the configuration transaction
		// (see channelProbeAPIHandler), so it bypasses the generic wrapper while
		// every other channel write keeps the transaction contract.
		if channelID, ok := channelProbePathChannelID(r); ok {
			channelProbeAPIHandler(st, rtr, svc, channelID)(w, r)
			return
		}
		wrapped(w, r)
	}
}
