// server_quality.go holds the findings read model, its grouping helpers and the quality handlers.

package monitor

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	auditpkg "github.com/kingfs/Trajecta/internal/audit"
	"github.com/kingfs/Trajecta/internal/detector"
	"github.com/kingfs/Trajecta/internal/findingtext"
	"github.com/kingfs/Trajecta/internal/store"
	"github.com/kingfs/Trajecta/pkg/observe"
)

type findingListResponse struct {
	ID       string        `json:"id"`
	Items    []findingView `json:"items"`
	Total    int           `json:"total"`
	Page     int           `json:"page,omitempty"`
	PageSize int           `json:"page_size,omitempty"`
	Severity string        `json:"severity,omitempty"`
	Category string        `json:"category,omitempty"`
}

type findingView struct {
	ID              string  `json:"id"`
	TraceID         string  `json:"trace_id"`
	Category        string  `json:"category"`
	Severity        string  `json:"severity"`
	Confidence      float64 `json:"confidence"`
	Title           string  `json:"title"`
	Description     string  `json:"description,omitempty"`
	TitleZh         string  `json:"title_zh,omitempty"`
	DescriptionZh   string  `json:"description_zh,omitempty"`
	EvidencePath    string  `json:"evidence_path"`
	EvidenceExcerpt string  `json:"evidence_excerpt,omitempty"`
	NodeID          string  `json:"node_id,omitempty"`
	Detector        string  `json:"detector"`
	DetectorVersion string  `json:"detector_version"`
	// Source distinguishes the persisted analyzer finding from an advisory
	// XIR/detect item surfaced on the same read path.
	Source    string    `json:"source,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	// MatchHash is the store's keyed fingerprint of the exact matched bytes. It
	// is the grouping key across nodes and across the analyzer/XIR planes; the
	// value itself is never part of this view.
	MatchHash string `json:"match_hash,omitempty"`
	// OccurrenceCount and Locations present one issue with every place it was
	// proven. Locations always carries the full list, with one entry for a
	// single-occurrence finding.
	OccurrenceCount int                   `json:"occurrence_count,omitempty"`
	Locations       []findingLocationView `json:"locations,omitempty"`
}

// findingLocationView is one place a grouped finding was proven. The
// finding_id is enough for the existing locate read; node_path is the
// human-readable fallback when the node id is not in the current parse.
type findingLocationView struct {
	FindingID string `json:"finding_id"`
	NodeID    string `json:"node_id,omitempty"`
	NodePath  string `json:"node_path,omitempty"`
	Source    string `json:"source,omitempty"`
}

func findingListAPIHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.NotFound(w, r)
			return
		}
		filter := store.FindingFilter{
			Category: strings.TrimSpace(r.URL.Query().Get("category")),
			Severity: strings.TrimSpace(r.URL.Query().Get("severity")),
		}
		limit := parseInt(r.URL.Query().Get("limit"), 50)
		if limit <= 0 {
			limit = 50
		}
		if limit > 200 {
			limit = 200
		}
		page := parseInt(r.URL.Query().Get("page"), 1)
		if page < 1 {
			page = 1
		}
		findings, total, err := st.ListAllFindingsPage(filter, limit, (page-1)*limit)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		items := make([]findingView, 0, len(findings))
		for _, finding := range findings {
			items = append(items, findingViewFromObservation(finding))
		}
		writeJSON(w, http.StatusOK, findingListResponse{
			Items:    items,
			Total:    total,
			Page:     page,
			PageSize: limit,
			Severity: filter.Severity,
			Category: filter.Category,
		})
	}
}

func handleTraceFindings(w http.ResponseWriter, r *http.Request, st *store.Store, entry store.LogEntry, det *detector.Runtime, suppressed func(rule string, value []byte) bool) {
	filter := store.FindingFilter{
		Category: strings.TrimSpace(r.URL.Query().Get("category")),
		Severity: strings.TrimSpace(r.URL.Query().Get("severity")),
	}
	// Read the whole trace, then merge and group, then filter. Filtering first
	// would hide the analyzer row from the cross-plane duplicate check, so a
	// category view would show the advisory XIR copy of a value the default
	// view already attributes to the analyzer.
	findings, err := st.ListFindings(entry.ID, store.FindingFilter{})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	items := make([]findingView, 0, len(findings))
	for _, finding := range findings {
		items = append(items, findingViewFromObservation(finding))
	}
	items = append(items, xirFindings(st, entry, items, det, suppressed)...)
	items = filterFindingViews(groupFindingViews(items), filter)
	writeJSON(w, http.StatusOK, findingListResponse{
		ID:       entry.ID,
		Items:    items,
		Total:    len(items),
		Severity: filter.Severity,
		Category: filter.Category,
	})
}

// filterFindingViews applies the list's category/severity filter to grouped
// cards. Every location in a group shares the representative's category, so the
// filter never splits a card.
func filterFindingViews(items []findingView, filter store.FindingFilter) []findingView {
	if filter.Category == "" && filter.Severity == "" {
		return items
	}
	out := make([]findingView, 0, len(items))
	for _, item := range items {
		if filter.Category != "" && item.Category != filter.Category {
			continue
		}
		if filter.Severity != "" && item.Severity != filter.Severity {
			continue
		}
		out = append(out, item)
	}
	return out
}

func findingViewFromObservation(finding observe.Finding) findingView {
	titleZh, descriptionZh := findingtext.Localize(finding.Title, finding.Description)
	return findingView{
		ID:              finding.ID,
		TraceID:         finding.TraceID,
		Category:        finding.Category,
		Severity:        string(finding.Severity),
		Confidence:      finding.Confidence,
		Title:           finding.Title,
		Description:     finding.Description,
		TitleZh:         titleZh,
		DescriptionZh:   descriptionZh,
		EvidencePath:    finding.EvidencePath,
		EvidenceExcerpt: finding.EvidenceExcerpt,
		NodeID:          finding.NodeID,
		MatchHash:       finding.MatchHash,
		Detector:        finding.Detector,
		DetectorVersion: finding.DetectorVersion,
		Source:          "analyzer",
		CreatedAt:       finding.CreatedAt,
	}
}

// xirFindings surfaces the on-demand XIR/detect detections that the persisted
// analyzer pass did not already record. They are advisory and never carry the
// matched value; the source field keeps the two planes distinguishable.
func xirFindings(st *store.Store, entry store.LogEntry, existing []findingView, detectors *detector.Runtime, suppressed func(rule string, value []byte) bool) []findingView {
	if strings.TrimSpace(entry.LogPath) == "" {
		return nil
	}
	inspector := auditpkg.New()
	inspector.Detectors = detectors
	inspector.Suppressed = suppressed
	result, err := inspector.InspectFile(context.Background(), entry.LogPath)
	if err != nil {
		return nil
	}
	seen := make(map[string]struct{}, len(existing))
	for _, item := range existing {
		seen[item.EvidencePath+"\x00"+item.Title] = struct{}{}
	}
	out := make([]findingView, 0, len(result.Detections))
	for _, detection := range result.Detections {
		item := xirDetectionFinding(entry.ID, entry.Header.Meta.Time, detection, st.MatchFingerprint(detection.Matched))
		key := item.EvidencePath + "\x00" + item.Title
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		// The exact-path check above can never fire across the two planes: the
		// analyzer titles a credential finding "Credential: <rule>" while the
		// XIR plane titles it "Sensitive data: <rule>", and the two projections
		// name the same node with different paths. Compare the rule and the
		// value instead, so a trace that the analyzer already covered does not
		// show every matched value twice.
		if coveredByAnalyzer(item, existing) {
			continue
		}
		out = append(out, item)
	}
	return out
}

// coveredByAnalyzer reports whether a persisted analyzer finding already proves
// the same rule at the same value. A new row carries the match hash, so the
// hash decides; a row written before match_hash existed carries only its place,
// which is the coarsest common key. A different value of the same rule at the
// same place is still a second finding and is kept.
func coveredByAnalyzer(item findingView, existing []findingView) bool {
	rule := findingRule(item.Title)
	if rule == "" {
		return false
	}
	category := findingGroupCategory(item)
	hash := strings.TrimSpace(item.MatchHash)
	place := findingPathPlace(item.EvidencePath)
	for _, have := range existing {
		if findingGroupCategory(have) != category || findingRule(have.Title) != rule {
			continue
		}
		haveHash := strings.TrimSpace(have.MatchHash)
		switch {
		case haveHash != "" && hash != "":
			if haveHash == hash {
				return true
			}
		case findingPathPlace(have.EvidencePath) == place:
			return true
		}
	}
	return false
}

func xirDetectionFinding(traceID string, when time.Time, detection auditpkg.Detection, matchHash string) findingView {
	severity := "low"
	switch {
	case detection.Confidence >= 0.9:
		severity = "high"
	case detection.Confidence >= 0.7:
		severity = "medium"
	}
	if when.IsZero() {
		when = time.Now().UTC()
	}
	title := "Sensitive data: " + detection.Rule
	description := "Advisory XIR detection; the matched value is not included."
	titleZh, descriptionZh := findingtext.Localize(title, description)
	return findingView{
		// Path last: a JSON path can itself contain a colon (a member name
		// such as "X-Trace: id"), so the rule and start must come first.
		ID:              "xir:" + detection.Rule + ":" + strconv.Itoa(detection.Start) + ":" + detection.Path,
		TraceID:         traceID,
		Category:        "secret_leak",
		Severity:        severity,
		Confidence:      detection.Confidence,
		Title:           title,
		Description:     description,
		TitleZh:         titleZh,
		DescriptionZh:   descriptionZh,
		EvidencePath:    detection.Path,
		NodeID:          detection.Path,
		MatchHash:       matchHash,
		Detector:        "pkg/detect/secretmask",
		DetectorVersion: "xir",
		Source:          "xir",
		CreatedAt:       when,
	}
}

// findingRule strips the detector-specific title prefix so the analyzer and
// XIR planes, which name the same rule differently, share a grouping key.
func findingRule(title string) string {
	if strings.HasPrefix(title, "Personal data: ") {
		rule := strings.TrimSpace(strings.TrimPrefix(title, "Personal data: "))
		// The analyzer names the kind (`chinese_id`, `mobile`); the XIR
		// rule is the full `pii.*` name. Normalize so the two planes share
		// a key.
		if rule == "mobile" {
			return "pii.cn_mobile"
		}
		if !strings.HasPrefix(rule, "pii.") {
			return "pii." + rule
		}
		return rule
	}
	for _, prefix := range []string{"Credential: ", "Sensitive data: "} {
		if strings.HasPrefix(title, prefix) {
			return strings.TrimSpace(strings.TrimPrefix(title, prefix))
		}
	}
	return strings.TrimSpace(title)
}

// findingGroupCategory lets an advisory XIR secret_leak share a group with the
// analyzer finding that names the same rule. The category stays a display
// detail on the representative; only the key needs to agree.
func findingGroupCategory(item findingView) string {
	if item.Category != "secret_leak" {
		return item.Category
	}
	if strings.HasPrefix(findingRule(item.Title), "pii.") {
		return "pii_leak"
	}
	return "credential_leak"
}

// findingPathPlace names the container a finding path belongs to, unifying the
// two path vocabularies: the analyzer names a Responses input item `$.input[N]`
// while the XIR audit projection names the same item `$.messages[N].parts[K]`.
// A finding on a message's content part and one on the message itself therefore
// share a place, which is what the legacy grouping key and the cross-plane
// duplicate check need.
func findingPathPlace(path string) string {
	value := strings.TrimSpace(path)
	if i := strings.Index(value, "#path#"); i >= 0 {
		value = strings.TrimSpace(value[i+len("#path#"):])
	}
	for _, prefix := range []string{"$.messages[", "$.input["} {
		if !strings.HasPrefix(value, prefix) {
			continue
		}
		end := strings.Index(value[len(prefix):], "]")
		if end < 0 {
			continue
		}
		index, err := strconv.Atoi(value[len(prefix) : len(prefix)+end])
		if err != nil || index < 0 {
			continue
		}
		// Canonical form: `[01]` and `[1]` name the same item.
		return "$.message[" + strconv.Itoa(index) + "]"
	}
	return value
}

func findingGroupKey(item findingView) string {
	rule := findingRule(item.Title)
	if hash := strings.TrimSpace(item.MatchHash); hash != "" {
		return findingGroupCategory(item) + "\x00" + rule + "\x00" + hash
	}
	// Rows written before match_hash existed. The place, not the full path:
	// the projection copies a message's text onto the message node, so the
	// same bytes were recorded once for the message and once for its content
	// part. The redacted excerpt keeps two different values of one rule in one
	// message apart. XIR rows carry no excerpt, so for them the place alone is
	// the key.
	return findingGroupCategory(item) + "\x00" + rule + "\x00" + findingPathPlace(item.EvidencePath) + "\x00" + item.EvidenceExcerpt
}

// groupFindingViews folds one issue with N occurrences into one view. The
// representative is the analyzer item when one exists (it carries a stable
// database id and a redacted excerpt); every item keeps its own location so the
// reader can still jump to each proof.
func groupFindingViews(items []findingView) []findingView {
	order := make([]string, 0, len(items))
	groups := make(map[string]*findingView, len(items))
	locations := make(map[string][]findingLocationView, len(items))
	for _, item := range items {
		key := findingGroupKey(item)
		group, ok := groups[key]
		if !ok {
			representative := item
			representative.OccurrenceCount = 0
			representative.Locations = nil
			groups[key] = &representative
			group = &representative
			order = append(order, key)
		} else if group.Source != "analyzer" && item.Source == "analyzer" {
			representative := item
			representative.OccurrenceCount = 0
			representative.Locations = nil
			*group = representative
		}
		if group.MatchHash == "" && item.MatchHash != "" {
			group.MatchHash = item.MatchHash
		}
		locations[key] = append(locations[key], findingLocationView{
			FindingID: item.ID,
			NodeID:    item.NodeID,
			NodePath:  item.EvidencePath,
			Source:    item.Source,
		})
	}
	out := make([]findingView, 0, len(order))
	for _, key := range order {
		group := groups[key]
		group.Locations = locations[key]
		group.OccurrenceCount = len(group.Locations)
		out = append(out, *group)
	}
	return out
}

func findingViewsFromObservations(findings []observe.Finding) []findingView {
	out := make([]findingView, 0, len(findings))
	for _, finding := range findings {
		out = append(out, findingViewFromObservation(finding))
	}
	return out
}
