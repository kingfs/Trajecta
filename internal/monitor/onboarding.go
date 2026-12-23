// onboarding.go holds the read-only Overview onboarding checklist endpoint.

package monitor

import (
	"net/http"
	"strings"

	"github.com/kingfs/Trajecta/internal/auth"
	"github.com/kingfs/Trajecta/internal/channel"
	"github.com/kingfs/Trajecta/internal/store"
)

type onboardingStep struct {
	Key          string `json:"key"`
	Done         bool   `json:"done"`
	FirstTraceID string `json:"first_trace_id,omitempty"`
}

type onboardingResponse struct {
	Steps          []onboardingStep `json:"steps"`
	Completed      bool             `json:"completed"`
	CompletedCount int              `json:"completed_count"`
	Total          int              `json:"total"`
}

// onboardingAPIHandler answers GET /api/onboarding for the signed-in user.
//
// Every step is derived from facts that already exist - enabled channels and
// routable channel models, the current user's active API tokens, and the logs
// index - so the endpoint never creates a table, writes app_settings or touches
// the recording and routing paths. It is deliberately separate from
// /api/overview so the dashboard payload does not grow for every poll.
func onboardingAPIHandler(st *store.Store, authStore *auth.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.NotFound(w, r)
			return
		}
		if st == nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "store not configured"})
			return
		}
		principal, ok := auth.PrincipalFromContext(r.Context())
		if !ok || strings.TrimSpace(principal.Username) == "" {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}

		channelDone, err := onboardingChannelReady(st)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "onboarding channel: " + err.Error()})
			return
		}
		tokenDone := false
		// serve always mounts the auth store, but isolated test fixtures run the
		// anonymous verifier without one. The token step then simply stays open
		// while the channel and trace facts are still answered; a 503 here would
		// turn every Overview visit in such a harness into a console error.
		if authStore != nil {
			tokens, err := authStore.ListTokens(r.Context(), principal.Username)
			if err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "onboarding tokens: " + err.Error()})
				return
			}
			for _, token := range tokens {
				if tokenStatus(token) == "active" {
					tokenDone = true
					break
				}
			}
		}
		firstTraceID, traceDone, err := st.FirstClientVisibleTraceID()
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "onboarding trace: " + err.Error()})
			return
		}

		traceStep := onboardingStep{Key: "trace", Done: traceDone}
		if traceDone {
			traceStep.FirstTraceID = firstTraceID
		}
		steps := []onboardingStep{
			{Key: "channel", Done: channelDone},
			{Key: "token", Done: tokenDone},
			traceStep,
		}
		completedCount := 0
		for _, step := range steps {
			if step.Done {
				completedCount++
			}
		}
		writeJSON(w, http.StatusOK, onboardingResponse{
			Steps:          steps,
			Completed:      completedCount == len(steps),
			CompletedCount: completedCount,
			Total:          len(steps),
		})
	}
}

// onboardingChannelReady reports whether at least one enabled channel has an
// enabled, routable channel_models row. Routability is channel.ModelRoutable
// (the same rule the channel service uses to project runtime targets), so a
// model the latest successful sync dropped is excluded while an operator
// declared or not-yet-probed model still counts. Probe health is not a routing
// condition and last_probe_status is deliberately not consulted.
//
// The channel read is the metadata projection, not ListChannelConfigs: only
// Enabled and LastProbeAt are needed, so decryption of every channel API
// key/header is pointless and one undecryptable secret must not fail the whole
// checklist (the model square and plugins read the same way).
func onboardingChannelReady(st *store.Store) (bool, error) {
	channels, err := st.ListChannelConfigMetadata()
	if err != nil {
		return false, err
	}
	enabledChannels := make(map[string]store.ChannelConfigRecord, len(channels))
	for _, record := range channels {
		if record.Enabled {
			enabledChannels[record.ID] = record
		}
	}
	if len(enabledChannels) == 0 {
		return false, nil
	}
	models, err := st.ListChannelModels("", true)
	if err != nil {
		return false, err
	}
	for _, model := range models {
		record, ok := enabledChannels[model.ChannelID]
		if !ok {
			continue
		}
		if channel.ModelRoutable(record, model) {
			return true, nil
		}
	}
	return false, nil
}
