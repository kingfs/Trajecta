// Detection-plugin endpoints: the compiled internal/detector catalog plus the
// runtime enable/disable state and per-plugin settings stored in app_settings
// under plugins.detectors. It mirrors the channel-plugin endpoints
// (server_plugins.go): an admin-only GET list and PATCH toggle. Toggling a
// detector republishes the runtime snapshot so the masking coordinator, the
// audit projection and the reanalysis runner pick up the change without a
// restart. Disabling a hot-lane masking plugin while stand-in mappings exist
// requires an explicit force, the detection analogue of plugin_in_use.

package monitor

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/kingfs/Trajecta/internal/detector"
	"github.com/kingfs/Trajecta/internal/opaudit"
	"github.com/kingfs/Trajecta/internal/platform/httpx"
	"github.com/kingfs/Trajecta/internal/store"
	"github.com/kingfs/Trajecta/pkg/identify"
)

type detectorPluginItem struct {
	detector.Plugin
	Enabled  bool            `json:"enabled"`
	Settings json.RawMessage `json:"settings,omitempty"`
}

type detectorPluginsResponse struct {
	Items     []detectorPluginItem `json:"items"`
	UpdatedAt time.Time            `json:"updated_at,omitempty"`
	// Capabilities is the detection capability manifest derived from the same
	// rule table the engine runs (pkg/identify): the shapes this build can
	// detect, grouped into credentials, personal data and access indicators. It
	// is what the plugin page displays as "what we can detect", independent of
	// the toggleable observation plugins.
	Capabilities []identify.Capability `json:"capabilities"`
}

func detectorPluginItemFrom(p detector.Plugin, cfg detector.Config) detectorPluginItem {
	return detectorPluginItem{
		Plugin:   p,
		Enabled:  cfg.IsEnabled(p.ID),
		Settings: cfg.SettingsFor(p.ID),
	}
}

// detectorPluginsAPIHandler serves GET /api/detector-plugins: the full detection
// catalog with enablement and per-plugin settings. Admin-only at registration.
func detectorPluginsAPIHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
			return
		}
		if st == nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "store not configured"})
			return
		}
		cfg, err := detector.LoadConfig(r.Context(), st)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		plugins := detector.Plugins()
		items := make([]detectorPluginItem, 0, len(plugins))
		for _, p := range plugins {
			items = append(items, detectorPluginItemFrom(p, cfg))
		}
		writeJSON(w, http.StatusOK, detectorPluginsResponse{Items: items, UpdatedAt: cfg.UpdatedAt, Capabilities: identify.Capabilities()})
	}
}

type detectorPluginPatchRequest struct {
	Enabled *bool `json:"enabled"`
	// Settings replaces the plugin's opaque configuration when present. A nil
	// Settings leaves the existing value untouched.
	Settings json.RawMessage `json:"settings,omitempty"`
	// Force acknowledges the disable check: the caller has seen the mapping
	// count and still wants to stop the hot-lane detector.
	Force bool `json:"force"`
}

// detectorPluginDetailAPIHandler serves PATCH /api/detector-plugins/{id}. It
// updates enablement and/or settings, persists the row and republishes the
// runtime. Disabling a hot-lane plugin while the vault holds stand-in mappings
// answers 409 plugin_in_use unless force is set.
func detectorPluginDetailAPIHandler(st *store.Store, rt *detector.Runtime, mappings SecretMappingAdmin) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if rejectStructuralNonCanonicalWritePath(w, r) {
			return
		}
		if r.Method != http.MethodPatch {
			w.Header().Set("Allow", http.MethodPatch)
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
			return
		}
		if st == nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "store not configured"})
			return
		}
		id := strings.Trim(strings.TrimPrefix(pathClean(r.URL.Path), "/api/detector-plugins/"), "/")
		reg, ok := detector.Lookup(id)
		if !ok {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "plugin not found"})
			return
		}
		var req detectorPluginPatchRequest
		if err := httpx.DecodeJSON(w, r, &req, httpx.DefaultMaxBodyBytes); err != nil {
			writeJSON(w, httpx.StatusForError(err), map[string]string{"error": "invalid plugin payload"})
			return
		}
		if req.Enabled == nil && req.Settings == nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "enabled or settings is required"})
			return
		}
		// A builtin DFA detection capability is compiled infrastructure, not a
		// toggleable algorithm: it cannot be disabled. Settings (rule-level
		// switches) remain writable; only the enable gate is rejected.
		if req.Enabled != nil && !*req.Enabled && reg.Plugin.AlwaysOn {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error":   "plugin_builtin",
				"message": "builtin DFA detection is always on and cannot be disabled; it is a compiled capability, not a toggleable algorithm",
			})
			return
		}
		var (
			updated detector.Config
			snap    *detector.Snapshot
		)
		// The read-modify-write runs inside the configuration transaction, so
		// two concurrent PATCHes cannot both start from the same snapshot and
		// have the later writer overwrite the earlier one. The candidate is
		// compiled before commit and installed afterwards; Install cannot fail,
		// so the stored row and the live snapshot cannot disagree.
		err := st.ConfigurationTransaction(r.Context(), func(tx *store.Store, commit func() error) error {
			cfg, err := detector.LoadConfig(r.Context(), tx)
			if err != nil {
				return err
			}
			// Validate the targeted plugin's settings even when the plugin is
			// currently disabled: ValidateConfig only compiles enabled plugins,
			// so a disabled plugin's invalid settings would otherwise be saved
			// and fail later when it is enabled.
			if req.Settings != nil {
				if err := detector.ValidatePluginSettings(id, req.Settings); err != nil {
					return &pluginPatchRejection{status: http.StatusBadRequest, body: map[string]string{"error": "invalid plugin settings: " + err.Error()}}
				}
			}
			if req.Enabled != nil && !*req.Enabled && reg.Plugin.HasLane(detector.LaneHot) && !req.Force {
				if count := mappingCount(r.Context(), mappings); count > 0 {
					return &pluginPatchRejection{status: http.StatusConflict, body: map[string]any{
						"error":         "plugin_in_use",
						"message":       "plugin has stand-in mappings; disabling it stops masking new values. Confirm with force.",
						"mapping_count": count,
					}}
				}
			}
			if req.Enabled != nil {
				enabled := make(map[string]bool, len(cfg.Enabled))
				for _, existing := range cfg.Enabled {
					enabled[existing] = true
				}
				enabled[id] = *req.Enabled
				cfg.Enabled = cfg.Enabled[:0]
				for pluginID, on := range enabled {
					if on {
						cfg.Enabled = append(cfg.Enabled, pluginID)
					}
				}
				sort.Strings(cfg.Enabled)
			}
			if req.Settings != nil {
				if cfg.Settings == nil {
					cfg.Settings = make(map[string]json.RawMessage)
				}
				cfg.Settings[id] = req.Settings
			}
			if err := detector.ValidateConfig(cfg); err != nil {
				return &pluginPatchRejection{status: http.StatusBadRequest, body: map[string]string{"error": "invalid plugin settings: " + err.Error()}}
			}
			if rt != nil {
				compiled, err := rt.CompileConfig(cfg)
				if err != nil {
					return &pluginPatchRejection{status: http.StatusBadRequest, body: map[string]string{"error": "invalid plugin settings: " + err.Error()}}
				}
				snap = compiled
			}
			if err := detector.SaveConfig(r.Context(), tx, cfg); err != nil {
				return err
			}
			updated = cfg
			opaudit.SetTarget(r.Context(), "plugin", reg.Plugin.ID, reg.Plugin.Name)
			summary := map[string]any{}
			if req.Enabled != nil {
				summary["enabled"] = *req.Enabled
			}
			if req.Settings != nil {
				summary["settings_updated"] = true
			}
			if req.Force {
				summary["force"] = true
			}
			opaudit.SetChangeSummary(r.Context(), summary)
			if err := opaudit.RecordSuccessInTx(r.Context(), opaudit.NewRecorder(st), tx); err != nil {
				return err
			}
			return commit()
		})
		if err != nil {
			var rejection *pluginPatchRejection
			if errors.As(err, &rejection) {
				writeJSON(w, rejection.status, rejection.body)
				return
			}
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		opaudit.MarkHandled(r.Context())
		if rt != nil && snap != nil {
			rt.Install(snap)
		}
		writeJSON(w, http.StatusOK, detectorPluginItemFrom(reg.Plugin, updated))
	}
}

// pluginPatchRejection carries an HTTP response out of a transaction callback:
// returning it rolls the transaction back and the handler writes the status
// after the callback returns.
type pluginPatchRejection struct {
	status int
	body   any
}

func (e *pluginPatchRejection) Error() string { return "plugin patch rejected" }

// mappingCount reads the live vault's mapping count for the disable check. A nil
// vault or a read failure reports zero so the check fails open (the badge is
// advisory; disabling still stops detection).
func mappingCount(ctx context.Context, mappings SecretMappingAdmin) int {
	if mappings == nil {
		return 0
	}
	stats, err := mappings.MappingStats()
	if err != nil {
		return 0
	}
	return stats.EntryCount
}
