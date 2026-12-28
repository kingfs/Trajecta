package analyzer

import (
	"github.com/kingfs/Trajecta/pkg/observe"
	"github.com/kingfs/Trajecta/pkg/xir/hook"
)

// observationNodePoints maps every node in an observation to the XIR hook
// point it represents. The observation projection predates the hook.Point
// vocabulary and is not a one-to-one copy of the XIR audit tree, so the mapping
// is reconstructed here from the request/response trees and node kinds.
//
// A detector declares the points it acts on (via plugin.Points) and skips a
// node whose mapped point is outside that set. This gives observation
// detectors the same field-scoped behaviour the audit lane gets from
// Snapshot.AuditEngineFor, and keeps a canary planted in the system prompt from
// being flagged by a detector that only watches output and tool traffic.
func observationNodePoints(obs observe.TraceObservation) map[string]hook.Point {
	points := make(map[string]hook.Point, 32)
	var add func(nodes []observe.SemanticNode, section string, parent hook.Point)
	add = func(nodes []observe.SemanticNode, section string, parent hook.Point) {
		for _, node := range nodes {
			point := classifyObservationNode(node, section, parent)
			if node.ID != "" {
				if _, exists := points[node.ID]; !exists {
					points[node.ID] = point
				}
			}
			add(node.Children, section, point)
		}
	}
	// Request tree.
	add(obs.Request.Instructions, "request", hook.PointRequestSystem)
	add(obs.Request.Messages, "request", "")
	add(obs.Request.Inputs, "request", "")
	add(obs.Request.Tools, "request", hook.PointRequestToolDecl)
	add(obs.Request.Nodes, "request", "")
	// Response tree.
	add(obs.Response.Outputs, "response", hook.PointResponseOutput)
	add(obs.Response.Candidates, "response", hook.PointResponseOutput)
	add(obs.Response.Refusals, "response", hook.PointResponseOutput)
	add(obs.Response.Safety, "response", hook.PointResponseOutput)
	add(obs.Response.ToolCalls, "response", hook.PointResponseToolCall)
	add(obs.Response.ToolResults, "response", hook.PointResponseToolResult)
	add(obs.Response.Reasoning, "response", hook.PointResponseReasoning)
	add(obs.Response.Errors, "response", hook.PointResponseError)
	add(obs.Response.Nodes, "response", hook.PointResponseOutput)
	// Stream-accumulated nodes are response-side.
	add(obs.Stream.AccumulatedToolCalls, "response", hook.PointResponseToolCall)
	add(obs.Stream.Errors, "response", hook.PointResponseError)
	return points
}

// classifyObservationNode maps one node using its normalized type first (the
// strongest signal), then its role, then the parent point. A child of a tool
// result or tool call keeps the enclosing point unless its own type says
// otherwise.
func classifyObservationNode(node observe.SemanticNode, section string, parent hook.Point) hook.Point {
	switch node.NormalizedType {
	case observe.NodeInstruction:
		return hook.PointRequestSystem
	case observe.NodeToolDeclaration:
		return hook.PointRequestToolDecl
	case observe.NodeToolCall, observe.NodeServerToolCall, observe.NodeToolCallDelta:
		if section == "request" {
			return hook.PointRequestToolCall
		}
		return hook.PointResponseToolCall
	case observe.NodeToolResult, observe.NodeServerToolResult:
		if section == "request" {
			return hook.PointRequestToolResult
		}
		return hook.PointResponseToolResult
	case observe.NodeReasoning:
		if section == "response" {
			return hook.PointResponseReasoning
		}
		if parent == hook.PointRequestToolResult {
			return parent
		}
		return hook.PointRequestMessage
	case observe.NodeError:
		if section == "request" {
			if parent != "" {
				return parent
			}
			return hook.PointRequestMessage
		}
		return hook.PointResponseError
	}
	if section == "request" {
		switch parent {
		case hook.PointRequestSystem, hook.PointRequestToolDecl, hook.PointRequestToolCall, hook.PointRequestToolResult:
			return parent
		}
		if node.Role == "system" || node.Role == "developer" {
			return hook.PointRequestSystem
		}
		if node.Role == "tool" {
			return hook.PointRequestToolResult
		}
		return hook.PointRequestMessage
	}
	switch parent {
	case hook.PointResponseReasoning, hook.PointResponseToolCall, hook.PointResponseToolResult, hook.PointResponseError:
		return parent
	}
	if node.Role == "tool" {
		return hook.PointResponseToolResult
	}
	return hook.PointResponseOutput
}

// fallbackObservationPoint is used only for a node absent from the observation
// trees (for example a synthetic test node without an ID). It mirrors the
// classifier's type-first rules.
func fallbackObservationPoint(node observe.SemanticNode) hook.Point {
	switch node.NormalizedType {
	case observe.NodeInstruction:
		return hook.PointRequestSystem
	case observe.NodeToolDeclaration:
		return hook.PointRequestToolDecl
	case observe.NodeToolCall, observe.NodeServerToolCall, observe.NodeToolCallDelta:
		return hook.PointResponseToolCall
	case observe.NodeToolResult, observe.NodeServerToolResult:
		return hook.PointResponseToolResult
	case observe.NodeReasoning:
		return hook.PointResponseReasoning
	case observe.NodeError:
		return hook.PointResponseError
	}
	if node.Role == "system" || node.Role == "developer" {
		return hook.PointRequestSystem
	}
	if node.Role == "tool" {
		return hook.PointRequestToolResult
	}
	return hook.PointResponseOutput
}

// preferredObservationText picks the single representation of a node that the
// content detectors should scan. Scanning every view (text + arguments + raw +
// json) would report the same value several times and feed JSON envelopes to
// literal rules; the semantic view is preferred, with tool-call arguments
// chosen for tool-call nodes because that is where their payload lives.
func preferredObservationText(node observe.SemanticNode) string {
	fromRaw := func() string {
		if len(node.Raw) > 0 {
			return string(node.Raw)
		}
		if len(node.JSON) > 0 {
			return string(node.JSON)
		}
		return ""
	}
	switch node.NormalizedType {
	case observe.NodeToolCall, observe.NodeServerToolCall, observe.NodeToolCallDelta:
		if args := observe.NodeArguments(node); args != "" {
			return args
		}
		if node.Text != "" {
			return node.Text
		}
		return fromRaw()
	default:
		if node.Text != "" {
			return node.Text
		}
		if args := observe.NodeArguments(node); args != "" {
			return args
		}
		return fromRaw()
	}
}
