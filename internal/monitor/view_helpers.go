// The small projection helpers the timeline read model shares with the legacy
// detail view. Task 2.19 moved that view to internal/app/query; the timeline is
// still the monitor's own view model, so its helpers stay here and app/query
// keeps private copies of the two rendering helpers it needs. They are pure
// formatting functions with no transport or store dependency.

package monitor

import (
	"encoding/json"
	"strings"
)

// firstNonEmpty returns the first value that is not blank.
func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

// normalizeEndpointLike strips the query string so an endpoint can be compared
// by path.
func normalizeEndpointLike(endpoint string) string {
	if endpoint == "" {
		return ""
	}
	if idx := strings.Index(endpoint, "?"); idx >= 0 {
		endpoint = endpoint[:idx]
	}
	return endpoint
}

func normalizeMessageRole(role string, msgType string) string {
	switch msgType {
	case "tool_result", "function_call_output":
		return "tool"
	default:
		return role
	}
}

func toolUseMessageType(endpoint string) string {
	if normalizeEndpointLike(endpoint) == "/v1/responses" {
		return "function_call"
	}
	return "tool_use"
}

func toolResultMessageType(endpoint string) string {
	if normalizeEndpointLike(endpoint) == "/v1/responses" {
		return "function_call_output"
	}
	return "tool_result"
}

func marshalPretty(v interface{}) string {
	b, _ := json.MarshalIndent(v, "", "  ")
	return string(b)
}

func marshalCompact(v interface{}) string {
	if v == nil {
		return ""
	}
	b, _ := json.Marshal(v)
	return string(b)
}
