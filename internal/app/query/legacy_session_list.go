package query

import (
	"context"
	"time"

	"github.com/kingfs/Trajecta/internal/store"
)

// Legacy session-list JSON for GET /api/sessions, mirroring
// internal/monitor.sessionListResponse (Task 1.37).

type SessionListLegacyResponse struct {
	Items       []SessionListLegacyItem `json:"items"`
	Page        int                     `json:"page"`
	PageSize    int                     `json:"page_size"`
	Total       int                     `json:"total"`
	TotalPages  int                     `json:"total_pages"`
	RefreshedAt time.Time               `json:"refreshed_at"`
}

type SessionListLegacyItem struct {
	SessionID      string                `json:"session_id"`
	SessionSource  string                `json:"session_source"`
	RequestCount   int                   `json:"request_count"`
	FirstSeen      time.Time             `json:"first_seen"`
	LastSeen       time.Time             `json:"last_seen"`
	LastModel      string                `json:"last_model"`
	Providers      []string              `json:"providers"`
	SuccessRequest int                   `json:"success_request"`
	FailedRequest  int                   `json:"failed_request"`
	SuccessRate    float64               `json:"success_rate"`
	TotalTokens    int                   `json:"total_tokens"`
	AvgTTFT        int                   `json:"avg_ttft"`
	TotalDuration  int64                 `json:"total_duration_ms"`
	StreamCount    int                   `json:"stream_count"`
	Project        *SessionProjectLegacy `json:"project,omitempty"`
}

type SessionProjectLegacy struct {
	Root          string `json:"root"`
	RootKey       string `json:"root_key"`
	Source        string `json:"source,omitempty"`
	LatestRoot    string `json:"latest_root,omitempty"`
	SwitchCount   int    `json:"switch_count,omitempty"`
	MultipleRoots bool   `json:"multiple_roots,omitempty"`
}

// LoadSessionListLegacy builds one page of the pre-transport session list. The
// project facet is session-scoped and parsed by the caller into the filter.
func LoadSessionListLegacy(ctx context.Context, st *store.Store, page, pageSize int, filter store.ListFilter) (SessionListLegacyResponse, error) {
	result, err := st.ListSessionPage(page, pageSize, filter)
	if err != nil {
		return SessionListLegacyResponse{}, err
	}
	response := SessionListLegacyResponse{
		Items:       make([]SessionListLegacyItem, 0, len(result.Items)),
		Page:        result.Page,
		PageSize:    result.PageSize,
		Total:       result.Total,
		TotalPages:  result.TotalPages,
		RefreshedAt: time.Now().UTC(),
	}
	for _, summary := range result.Items {
		response.Items = append(response.Items, SessionListLegacyItem{
			SessionID: summary.SessionID, SessionSource: summary.SessionSource,
			RequestCount: summary.RequestCount, FirstSeen: summary.FirstSeen, LastSeen: summary.LastSeen,
			LastModel: summary.LastModel, Providers: summary.Providers,
			SuccessRequest: summary.SuccessRequest, FailedRequest: summary.FailedRequest,
			SuccessRate: summary.SuccessRate, TotalTokens: summary.TotalTokens,
			AvgTTFT: summary.AvgTTFT, TotalDuration: summary.TotalDuration, StreamCount: summary.StreamCount,
		})
	}
	if len(response.Items) == 0 {
		return response, nil
	}
	ids := make([]string, 0, len(response.Items))
	for _, item := range response.Items {
		ids = append(ids, item.SessionID)
	}
	rollups, err := st.ListSessionProjects(ids)
	if err != nil {
		return SessionListLegacyResponse{}, err
	}
	for index := range response.Items {
		if rollup, ok := rollups[response.Items[index].SessionID]; ok {
			root, rootKey := rollup.CanonicalRoot, rollup.CanonicalKey
			if root == "" {
				root = rollup.Root
			}
			if rootKey == "" {
				rootKey = rollup.RootKey
			}
			response.Items[index].Project = &SessionProjectLegacy{
				Root: root, RootKey: rootKey, Source: rollup.Source,
				LatestRoot: rollup.LatestRoot, SwitchCount: rollup.SwitchCount,
			}
		}
	}
	return response, nil
}
