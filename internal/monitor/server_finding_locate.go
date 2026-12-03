package monitor

import (
	"context"
	"errors"
	"net/http"
	"os"
	"strconv"
	"strings"

	"github.com/kingfs/Trajecta/internal/analyzer"
	"github.com/kingfs/Trajecta/internal/store"
	"github.com/kingfs/Trajecta/pkg/observe"
)

// findingLocateResponse answers "which bytes did this finding see".
//
// The findings table stores a redacted excerpt (personal data is never repeated
// there) and no match column, so the value is recomputed from the current parse
// and returned for one authenticated read. A finding whose category has no
// single span - a safety block, a tool error - still gets the conversation
// anchor, with an empty value, so the existing jump keeps working.
type findingLocateResponse struct {
	ID        string `json:"id"`
	FindingID string `json:"finding_id"`
	Anchor    string `json:"anchor"`
	Value     string `json:"value,omitempty"`
	NodeID    string `json:"node_id,omitempty"`
	NodePath  string `json:"node_path,omitempty"`
	View      string `json:"view,omitempty"`
	Start     int    `json:"start,omitempty"`
	End       int    `json:"end,omitempty"`
}

func handleTraceFindingLocate(w http.ResponseWriter, r *http.Request, st *store.Store, entry store.LogEntry, findingID string) {
	// XIR detections are advisory and not persisted. They still carry a stable
	// synthetic id, so resolve that id from the current parse instead of
	// reporting a false "not found" when the reader clicks one.
	if strings.HasPrefix(findingID, "xir:") {
		payload, ok := locateXIRFinding(r.Context(), st, entry, findingID)
		if !ok {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "finding not found"})
			return
		}
		writeJSON(w, http.StatusOK, payload)
		return
	}
	findings, err := st.ListFindings(entry.ID, store.FindingFilter{})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "query findings: " + err.Error()})
		return
	}
	var finding observe.Finding
	found := false
	for _, item := range findings {
		if item.ID == findingID {
			finding = item
			found = true
			break
		}
	}
	if !found {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "finding not found"})
		return
	}
	observation, err := reparseTraceWithConfiguredEngine(r.Context(), st, entry.ID)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "trace cassette not found"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	payload := findingLocateResponse{
		ID:        entry.ID,
		FindingID: finding.ID,
		NodeID:    finding.NodeID,
	}
	if match, ok := analyzer.LocateFinding(observation, finding); ok {
		payload.Value = match.Text
		payload.NodeID = match.NodeID
		payload.NodePath = match.NodePath
		payload.View = match.View
		payload.Start = match.Start
		payload.End = match.End
	}
	anchors := conversationAnchors(observation)
	payload.Anchor = anchors[payload.NodeID]
	if payload.Anchor == "" {
		payload.Anchor = payload.NodeID
	}
	writeJSON(w, http.StatusOK, payload)
}

// locateXIRFinding resolves the synthetic id of an advisory XIR detection
// (`xir:<rule>:<start>:<path>`) to the conversation step the detection proves.
//
// The detection names a node in the XIR audit projection, whose paths are not
// the stored observation's paths: the projection calls a message content part
// `$.messages[N].parts[K]` while the observation calls it
// `$.messages[N].content`, and a Responses input item is `$.messages[N]` there
// and `$.input[N]` here. Resolving the exact path alone therefore returns an
// anchor the conversation cannot find; the projection place is what both
// vocabularies agree on. When even that fails the response carries an empty
// anchor and the reader gets the existing "location is no longer in the current
// parse" message instead of a button that silently does nothing.
func locateXIRFinding(ctx context.Context, st *store.Store, entry store.LogEntry, findingID string) (findingLocateResponse, bool) {
	parts := strings.SplitN(strings.TrimPrefix(findingID, "xir:"), ":", 3)
	if len(parts) != 3 {
		return findingLocateResponse{}, false
	}
	start, err := strconv.Atoi(parts[1])
	if err != nil || start < 0 || parts[1] == "" {
		return findingLocateResponse{}, false
	}
	path := parts[2]
	if path == "" {
		return findingLocateResponse{}, false
	}
	observation, err := reparseTraceWithConfiguredEngine(ctx, st, entry.ID)
	if err != nil {
		return findingLocateResponse{}, false
	}
	node := observationNodeForProjectionPath(observation, path)
	anchor := ""
	if node.ID != "" {
		anchor = conversationAnchors(observation)[node.ID]
	}
	return findingLocateResponse{
		ID:        entry.ID,
		FindingID: findingID,
		Anchor:    anchor,
		NodeID:    node.ID,
		NodePath:  node.Path,
		Start:     start,
	}, true
}

// observationNodeForProjectionPath finds the observation node an XIR audit
// path names. The exact path wins; otherwise the first node in the same place
// is used, which is the container the conversation renders as a step.
func observationNodeForProjectionPath(observation observe.TraceObservation, path string) observe.SemanticNode {
	nodes := observe.TraceNodes(observation)
	for _, node := range nodes {
		if node.Path == path {
			return node
		}
	}
	place := findingPathPlace(path)
	for _, node := range nodes {
		if place != "" && findingPathPlace(node.Path) == place {
			return node
		}
	}
	return observe.SemanticNode{}
}
