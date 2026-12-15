// Request-header grouping extraction, moved verbatim from store.go.

package store

import (
	"encoding/json"
	"net/textproto"
	"strings"
)

// ExtractGroupingInfoFromRequestHeaders derives the grouping identifiers from the
// raw request header block alone - the bytes the request line and headers occupy,
// ending at the blank line before the body. The recorder uses it while finalising a
// cassette so it never has to hold a whole recording in memory to compute them.
func ExtractGroupingInfoFromRequestHeaders(headers []byte) (GroupingInfo, error) {
	if len(headers) == 0 {
		return GroupingInfo{}, nil
	}
	return extractGroupingInfoFromRequest(headers)
}

// extractGroupingInfoFromRequest sanitizes the grouping identifiers it derives
// from request headers: they are stored as text and are used as grouping keys.
func extractGroupingInfoFromRequest(reqFull []byte) (GroupingInfo, error) {
	info, err := extractGroupingInfoFromRequestRaw(reqFull)
	if err != nil {
		return info, err
	}
	info.SessionID = sanitizeDBText(info.SessionID)
	info.SessionSource = sanitizeDBText(info.SessionSource)
	info.WindowID = sanitizeDBText(info.WindowID)
	info.ClientRequestID = sanitizeDBText(info.ClientRequestID)
	return info, nil
}

func extractGroupingInfoFromRequestRaw(reqFull []byte) (GroupingInfo, error) {
	headers := parseRawRequestHeaders(reqFull)
	info := GroupingInfo{
		WindowID:        strings.TrimSpace(headers.Get("X-Codex-Window-Id")),
		ClientRequestID: strings.TrimSpace(headers.Get("X-Client-Request-Id")),
	}
	if sessionID := firstHeaderValue(headers, "Session-Id", "Session_id"); sessionID != "" {
		info.SessionID = sessionID
		info.SessionSource = "header.session_id"
		return info, nil
	}

	if sessionID := strings.TrimSpace(headers.Get("X-Claude-Code-Session-Id")); sessionID != "" {
		info.SessionID = sessionID
		info.SessionSource = "header.x_claude_code_session_id"
		return info, nil
	}

	if rawMetadata := strings.TrimSpace(headers.Get("X-Codex-Turn-Metadata")); rawMetadata != "" {
		var metadata struct {
			SessionID string `json:"session_id"`
		}
		if err := json.Unmarshal([]byte(rawMetadata), &metadata); err == nil && strings.TrimSpace(metadata.SessionID) != "" {
			info.SessionID = strings.TrimSpace(metadata.SessionID)
			info.SessionSource = "header.x_codex_turn_metadata.session_id"
			return info, nil
		}
	}

	if info.WindowID != "" {
		info.SessionID = normalizeWindowSessionID(info.WindowID)
		if info.SessionID != "" {
			info.SessionSource = "header.x_codex_window_id"
			return info, nil
		}
	}

	info.SessionSource = "none"
	return info, nil
}

func parseRawRequestHeaders(reqFull []byte) textproto.MIMEHeader {
	headers := make(textproto.MIMEHeader)
	lines := strings.Split(string(reqFull), "\r\n")
	for idx, line := range lines {
		if idx == 0 || line == "" {
			continue
		}
		name, value, found := strings.Cut(line, ":")
		if !found {
			continue
		}
		headers.Add(textproto.CanonicalMIMEHeaderKey(strings.TrimSpace(name)), strings.TrimSpace(value))
	}
	return headers
}

func firstHeaderValue(headers textproto.MIMEHeader, names ...string) string {
	for _, name := range names {
		if value := strings.TrimSpace(headers.Get(name)); value != "" {
			return value
		}
	}
	return ""
}
