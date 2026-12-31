// Routing surface of the monitor API: the routing settings the UI reads and
// writes, the route inspection endpoint, and the failure views built from the
// stored routing facts. The former /api/routing/exchanges and
// /api/routing/summary endpoints were retired (P3 API-only dead-endpoint audit).

package monitor

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/kingfs/Trajecta/internal/opaudit"
	"github.com/kingfs/Trajecta/internal/platform/httpx"
	"github.com/kingfs/Trajecta/internal/routeplan"
	"github.com/kingfs/Trajecta/internal/router"
	"github.com/kingfs/Trajecta/internal/store"
)

type routingFailureSummaryView struct {
	Total    int                        `json:"total"`
	Reasons  []sessionCountItem         `json:"reasons"`
	Recent   []routingFailureItem       `json:"recent"`
	Timeline []routingFailureBucketItem `json:"timeline"`
}

type routingFailureItem struct {
	TraceID    string    `json:"trace_id"`
	Model      string    `json:"model"`
	Endpoint   string    `json:"endpoint"`
	RecordedAt time.Time `json:"recorded_at"`
	Reason     string    `json:"reason"`
	ErrorText  string    `json:"error_text,omitempty"`
	StatusCode int       `json:"status_code"`
}

type routingFailureBucketItem struct {
	Time  time.Time `json:"time"`
	Count int       `json:"count"`
}

type routingSettingsView struct {
	ResponsesStrategy string    `json:"responses_strategy"`
	SelectionPolicy   string    `json:"selection_policy"`
	PriorityMode      string    `json:"priority_mode"`
	PlanEngine        string    `json:"plan_engine"`
	RoutePlanLogLevel string    `json:"route_plan_log_level,omitempty"`
	UpdatedAt         time.Time `json:"updated_at,omitempty"`
}

type routingInspectRequest struct {
	Endpoint string `json:"endpoint"`
	Model    string `json:"model"`
	Stream   bool   `json:"stream"`
	Tools    bool   `json:"tools"`
}

type routingInspectResponse struct {
	Request     routingInspectRequest `json:"request"`
	Result      *routeplan.Result     `json:"result,omitempty"`
	Error       string                `json:"error,omitempty"`
	RefreshedAt time.Time             `json:"refreshed_at"`
}

const routingSettingsKey = "routing.settings"

func routingSettingsAPIHandler(st *store.Store, rtr *router.Router) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if st == nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "store not configured"})
			return
		}
		switch r.Method {
		case http.MethodGet:
			settings, err := loadRoutingSettings(r.Context(), st)
			if err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
				return
			}
			writeJSON(w, http.StatusOK, settings)
		case http.MethodPatch:
			var req routingSettingsView
			if err := httpx.DecodeJSON(w, r, &req, httpx.DefaultMaxBodyBytes); err != nil {
				writeJSON(w, httpx.StatusForError(err), map[string]string{"error": "invalid routing settings payload"})
				return
			}
			var saved routingSettingsView
			var validationErr error
			err := st.ConfigurationTransaction(r.Context(), func(tx *store.Store, commit func() error) error {
				current, err := loadRoutingSettings(r.Context(), tx)
				if err != nil {
					return err
				}
				merged := mergeRoutingSettings(current, req)
				if err := validateRoutingSettings(merged); err != nil {
					validationErr = err
					return err
				}
				merged.UpdatedAt = time.Now().UTC()
				if err := tx.SaveAppSettingJSON(r.Context(), routingSettingsKey, merged); err != nil {
					return err
				}
				saved = merged
				opaudit.SetChangeSummary(r.Context(), routingSettingsAuditSummary(current, merged))
				if err := opaudit.RecordSuccessInTx(r.Context(), opaudit.NewRecorder(st), tx); err != nil {
					return err
				}
				return commit()
			})
			if err != nil {
				if validationErr != nil {
					writeJSON(w, http.StatusBadRequest, map[string]string{"error": validationErr.Error()})
					return
				}
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
				return
			}
			// The success audit row committed inside the transaction above. Mark
			// handled before publishing the router snapshot: the audit records
			// the committed configuration, and the setters below re-check only
			// values the transaction already validated, so a publication error
			// would otherwise leave both a committed success row and a fallback
			// failure row for one request. If runtime publication ever becomes
			// fallible, record that outcome before marking handled.
			opaudit.MarkHandled(r.Context())
			if rtr != nil {
				// The proxy reads responses_strategy from this process-local
				// snapshot instead of querying app_settings per request; refresh
				// it now that the transaction above committed.
				if err := rtr.SetResponsesStrategy(routeplan.ResponsesStrategy(saved.ResponsesStrategy)); err != nil {
					writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
					return
				}
				if err := rtr.SetPriorityMode(saved.PriorityMode); err != nil {
					writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
					return
				}
				if err := rtr.SetPlanEngine(saved.PlanEngine); err != nil {
					writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
					return
				}
			}
			writeJSON(w, http.StatusOK, saved)
		default:
			http.NotFound(w, r)
		}
	}
}

// routingInspectAPIHandler answers "what would the router do for this request"
// by asking the live router itself. The handler used to project the stored
// channel rows into a second planner that re-derived capabilities, health and
// selection; that planner could disagree with the forwarding path. Router.Explain
// now runs the real selection core in dry-run mode, so the inspector reports the
// same decision (and the same rejection) the proxy would take.
func routingInspectAPIHandler(st *store.Store, rtr *router.Router) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		if st == nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "store not configured"})
			return
		}
		var req routingInspectRequest
		if err := httpx.DecodeJSON(w, r, &req, httpx.DefaultMaxBodyBytes); err != nil {
			writeJSON(w, httpx.StatusForError(err), map[string]string{"error": "invalid routing inspect payload"})
			return
		}
		if rtr == nil {
			// Production always has a live router; a test or a mis-wired
			// management server without one cannot preview a decision.
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "routing inspector requires a live router"})
			return
		}
		rawPath, err := routingInspectRawPath(req.Endpoint)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		settings, err := loadRoutingSettings(r.Context(), st)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		body, err := routingInspectBody(req)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		explained := rtr.Explain(router.ExplainRequest{
			RawPath:        rawPath,
			Body:           body,
			Strategy:       routeplan.ResponsesStrategy(settings.ResponsesStrategy),
			LocalAvailable: true,
		})
		resp := routingInspectResponse{
			Request:     req,
			Result:      &explained.Result,
			Error:       explained.Error,
			RefreshedAt: time.Now().UTC(),
		}
		writeJSON(w, http.StatusOK, resp)
	}
}

// routingInspectRawPath maps the inspect request's endpoint selector onto the
// client path the router plans for.
func routingInspectRawPath(value string) (string, error) {
	switch strings.TrimSpace(value) {
	case "", "responses", "/v1/responses":
		return "/v1/responses", nil
	case "chat_completions", "/v1/chat/completions":
		return "/v1/chat/completions", nil
	case "anthropic_messages", "/v1/messages":
		return "/v1/messages", nil
	default:
		return "", fmt.Errorf("unsupported endpoint %q", value)
	}
}

// routingInspectBody renders the prospective request body the router plans from.
// Only the fields the decision reads are set: the model, the stream flag, and,
// when requested, one stub tool so the tool-calling capability filter applies.
func routingInspectBody(req routingInspectRequest) ([]byte, error) {
	payload := map[string]any{
		"model":  strings.TrimSpace(req.Model),
		"stream": req.Stream,
	}
	if req.Tools {
		payload["tools"] = []map[string]any{{
			"type":     "function",
			"function": map[string]any{"name": "inspect_tool"},
		}}
	}
	return json.Marshal(payload)
}

func defaultRoutingSettings() routingSettingsView {
	return routingSettingsView{
		// Native Responses upstreams are preferred; the local Responses server
		// is only a fallback. This makes the decision follow the requested
		// model: a model served by a Responses-capable channel is proxied
		// as-is, while one served only by Chat Completions goes through the
		// local server. See docs/RESPONSES_RUNTIME.md.
		ResponsesStrategy: "auto",
		SelectionPolicy:   router.PolicyP2C,
		PriorityMode:      "compat",
		PlanEngine:        "legacy",
		RoutePlanLogLevel: "normal",
	}
}

func loadRoutingSettings(ctx context.Context, st *store.Store) (routingSettingsView, error) {
	settings := defaultRoutingSettings()
	if st == nil {
		return settings, nil
	}
	var persisted routingSettingsView
	found, err := st.LoadAppSettingJSON(ctx, routingSettingsKey, &persisted)
	if err != nil {
		return routingSettingsView{}, err
	}
	if found {
		settings = mergeRoutingSettings(settings, persisted)
	}
	if err := validateRoutingSettings(settings); err != nil {
		return defaultRoutingSettings(), nil
	}
	return settings, nil
}

func mergeRoutingSettings(base routingSettingsView, patch routingSettingsView) routingSettingsView {
	if strings.TrimSpace(patch.ResponsesStrategy) != "" {
		base.ResponsesStrategy = strings.TrimSpace(patch.ResponsesStrategy)
	}
	if strings.TrimSpace(patch.SelectionPolicy) != "" {
		base.SelectionPolicy = strings.TrimSpace(patch.SelectionPolicy)
	}
	if strings.TrimSpace(patch.PriorityMode) != "" {
		base.PriorityMode = strings.TrimSpace(patch.PriorityMode)
	}
	if strings.TrimSpace(patch.PlanEngine) != "" {
		base.PlanEngine = strings.TrimSpace(patch.PlanEngine)
	}
	if strings.TrimSpace(patch.RoutePlanLogLevel) != "" {
		base.RoutePlanLogLevel = strings.TrimSpace(patch.RoutePlanLogLevel)
	}
	if !patch.UpdatedAt.IsZero() {
		base.UpdatedAt = patch.UpdatedAt
	}
	return base
}

func validateRoutingSettings(settings routingSettingsView) error {
	switch routeplan.ResponsesStrategy(settings.ResponsesStrategy) {
	case routeplan.ResponsesStrategyAuto, routeplan.ResponsesStrategyPreferNative, routeplan.ResponsesStrategyPreferLocalServer, routeplan.ResponsesStrategyNativeOnly, routeplan.ResponsesStrategyLocalServerOnly:
	default:
		return fmt.Errorf("unsupported responses_strategy %q", settings.ResponsesStrategy)
	}
	switch settings.SelectionPolicy {
	case router.PolicyP2C, router.PolicyFirstAvailable:
	default:
		return fmt.Errorf("unsupported selection_policy %q", settings.SelectionPolicy)
	}
	switch settings.PriorityMode {
	case "", "compat", "strict":
	default:
		return fmt.Errorf("unsupported priority_mode %q", settings.PriorityMode)
	}
	switch settings.PlanEngine {
	case "", "legacy", "route":
	default:
		return fmt.Errorf("unsupported plan_engine %q", settings.PlanEngine)
	}
	switch settings.RoutePlanLogLevel {
	case "", "normal", "verbose":
	default:
		return fmt.Errorf("unsupported route_plan_log_level %q", settings.RoutePlanLogLevel)
	}
	return nil
}

func toRoutingFailureItems(records []store.RoutingFailureRecord) []routingFailureItem {
	out := make([]routingFailureItem, 0, len(records))
	for _, record := range records {
		out = append(out, routingFailureItem{
			TraceID:    record.TraceID,
			Model:      record.Model,
			Endpoint:   record.Endpoint,
			RecordedAt: record.RecordedAt,
			Reason:     record.Reason,
			ErrorText:  record.ErrorText,
			StatusCode: record.StatusCode,
		})
	}
	return out
}

func toRoutingFailureBucketItems(records []store.TimeCountItem) []routingFailureBucketItem {
	out := make([]routingFailureBucketItem, 0, len(records))
	for _, record := range records {
		out = append(out, routingFailureBucketItem{
			Time:  record.Time,
			Count: record.Count,
		})
	}
	return out
}

func routingFailureBucketSpec(window string) (time.Duration, int) {
	switch window {
	case "today":
		return time.Hour, 24
	case "7d":
		return 12 * time.Hour, 14
	case "30d":
		return 24 * time.Hour, 30
	case "all":
		return 24 * time.Hour, 14
	default:
		return time.Hour, 24
	}
}
