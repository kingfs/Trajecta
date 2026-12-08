// Operator triage of the findings inbox: the read overlay that attaches the
// stored decision to a finding group, and the batch write that changes it.
//
// The write is keyed by the fingerprint the read computed for a group, never by
// a trace_findings row id: those rows are derived and rewritten by every
// reparse. The grouping key itself lives with the read (findingGroupKey in
// server.go), so the endpoint and the overlay cannot disagree about which
// findings form one issue.

package monitor

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/kingfs/Trajecta/internal/auth"
	"github.com/kingfs/Trajecta/internal/store"
)

// findingTriageBatchLimit bounds one write. The inbox triages a page at a time
// (the list is capped at 200), so a larger batch is a caller mistake rather than
// a use case, and the cap keeps one request from holding the write lock for an
// unbounded number of rows.
const findingTriageBatchLimit = 500

// findingTriageStatusOpen is the write-side verb that clears a decision. It is
// not a stored status: the row is deleted, which is what puts the group back in
// the untriaged inbox.
const findingTriageStatusOpen = "open"

// findingTriageMaxFingerprintLen bounds one accepted fingerprint. The read
// returns 32 hex characters; the slack is for a future identity format, not for
// arbitrary text. Store rows are harmless without findings, so the endpoint
// does not try to resolve a fingerprint against the derived table (that would
// cost a group recomputation over every finding).
const findingTriageMaxFingerprintLen = 128

// findingTriageMaxNoteLen bounds the note; it is displayed in a list and has no
// reason to be longer than a paragraph.
const findingTriageMaxNoteLen = 2000

// findingTriageStateView is the operator state of one finding group.
type findingTriageStateView struct {
	Status    string    `json:"status"`
	Note      string    `json:"note"`
	UpdatedAt time.Time `json:"updated_at"`
}

type findingTriageRequest struct {
	Fingerprints []string `json:"fingerprints"`
	Status       string   `json:"status"`
	// Note is a pointer so an omitted note keeps the stored one while an
	// explicit empty string clears it: PATCH semantics on a POST body.
	Note *string `json:"note"`
}

type findingTriageResponse struct {
	Updated int `json:"updated"`
}

// findingTriageError carries a machine-readable code next to the human message,
// so the inbox can distinguish a bad status from a malformed body without
// matching on prose.
type findingTriageError struct {
	Error string `json:"error"`
	Code  string `json:"code"`
}

// attachFindingTriage fills each view's fingerprint and stored decision in
// place. All fingerprints of the page are read in one batched query, so opening
// a 200-row inbox is one extra read rather than one per finding.
func attachFindingTriage(st *store.Store, items []findingView) error {
	fingerprints := make([]string, 0, len(items))
	for i := range items {
		if items[i].Fingerprint == "" {
			items[i].Fingerprint = st.FindingTriageFingerprint(findingGroupKey(items[i]))
		}
		fingerprints = append(fingerprints, items[i].Fingerprint)
	}
	states, err := st.ListFindingTriage(fingerprints)
	if err != nil {
		return err
	}
	for i := range items {
		state, ok := states[items[i].Fingerprint]
		if !ok {
			continue
		}
		items[i].Triage = &findingTriageStateView{
			Status:    string(state.Status),
			Note:      state.Note,
			UpdatedAt: state.UpdatedAt,
		}
	}
	return nil
}

func findingTriageAPIHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, findingTriageError{Error: "method not allowed", Code: "method_not_allowed"})
			return
		}
		var req findingTriageRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, findingTriageError{Error: "invalid request body", Code: "invalid_body"})
			return
		}
		status := strings.ToLower(strings.TrimSpace(req.Status))
		clear := status == findingTriageStatusOpen
		if !clear {
			if !store.FindingTriageStatus(status).Valid() {
				writeJSON(w, http.StatusBadRequest, findingTriageError{
					Error: "status must be read, ignored, suppressed or open",
					Code:  "invalid_status",
				})
				return
			}
		}
		if req.Note != nil && len(*req.Note) > findingTriageMaxNoteLen {
			writeJSON(w, http.StatusBadRequest, findingTriageError{Error: "note is too long", Code: "note_too_long"})
			return
		}
		fingerprints, errCode, errMessage := normalizeFindingTriageFingerprints(req.Fingerprints)
		if errCode != "" {
			writeJSON(w, http.StatusBadRequest, findingTriageError{Error: errMessage, Code: errCode})
			return
		}
		var (
			updated int
			err     error
		)
		if clear {
			updated, err = st.DeleteFindingTriage(fingerprints)
		} else {
			principal, _ := auth.PrincipalFromContext(r.Context())
			updated, err = st.SaveFindingTriage(fingerprints, store.FindingTriageStatus(status), req.Note, principal.Username)
		}
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, findingTriageError{Error: "save finding triage: " + err.Error(), Code: "triage_failed"})
			return
		}
		writeJSON(w, http.StatusOK, findingTriageResponse{Updated: updated})
	}
}

// normalizeFindingTriageFingerprints trims, validates and de-duplicates a batch.
// Duplicates are folded rather than rejected: triaging the same group twice is
// the caller selecting both occurrences of one issue, and the stored state is the
// same either way.
func normalizeFindingTriageFingerprints(values []string) ([]string, string, string) {
	if len(values) > findingTriageBatchLimit {
		return nil, "batch_too_large", "at most 500 fingerprints per request"
	}
	out := make([]string, 0, len(values))
	seen := make(map[string]struct{}, len(values))
	for _, raw := range values {
		fingerprint := strings.TrimSpace(raw)
		if fingerprint == "" || len(fingerprint) > findingTriageMaxFingerprintLen {
			return nil, "invalid_fingerprint", "fingerprint must be 1-128 characters"
		}
		if _, ok := seen[fingerprint]; ok {
			continue
		}
		seen[fingerprint] = struct{}{}
		out = append(out, fingerprint)
	}
	if len(out) == 0 {
		return nil, "empty_batch", "at least one fingerprint is required"
	}
	return out, "", ""
}
