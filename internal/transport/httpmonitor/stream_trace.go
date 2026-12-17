package httpmonitor

import (
	"net/http"
	"strings"

	"github.com/kingfs/Trajecta/internal/app/query"
	auditpkg "github.com/kingfs/Trajecta/internal/audit"
	xiraudit "github.com/kingfs/Trajecta/pkg/xir/audit"
)

// writeSliceField writes a JSON array field, preserving the nil-versus-empty
// distinction of json.Marshal. Each element is encoded separately, so one very
// large message cannot force the whole response into one buffer.
func writeSliceField[T any](o *jsonObjectWriter, name string, items []T) {
	if items == nil {
		o.null(name)
		return
	}
	array := o.array(name)
	for i := range items {
		array.value(items[i])
	}
	array.close()
}

// writeTraceDetailStream emits the trace detail in its established shape. The
// large string fields are streamed from memory and the arrays are written one
// element at a time; the response is never assembled into one giant []byte.
func writeTraceDetailStream(w http.ResponseWriter, resp *query.DetailResponse) {
	sw := newStreamJSONWriter(w, http.StatusOK)
	o := sw.object()
	o.string("id", resp.ID)
	if resp.ResponseID != "" {
		o.string("response_id", resp.ResponseID)
	}
	if resp.RequestAuditID != "" {
		o.string("request_audit_id", resp.RequestAuditID)
	}
	if resp.ResponsesAudit != nil {
		o.value("responses_audit", resp.ResponsesAudit)
	}
	if resp.Session != nil {
		o.value("session", resp.Session)
	}
	o.value("header", resp.Header)
	writeSliceField(o, "events", resp.Events)
	writeSliceField(o, "messages", resp.Messages)
	writeSliceField(o, "tools", resp.Tools)
	o.stringReader("ai_content", strings.NewReader(resp.AIContent))
	o.stringReader("ai_reasoning", strings.NewReader(resp.AIReasoning))
	writeSliceField(o, "ai_blocks", resp.AIBlocks)
	writeSliceField(o, "tool_calls", resp.ToolCalls)
	if len(resp.UpstreamCalls) > 0 {
		writeSliceField(o, "upstream_calls", resp.UpstreamCalls)
	}
	if resp.SelectedUpstreamHealth != nil {
		o.value("selected_upstream_health", resp.SelectedUpstreamHealth)
	}
	o.value("performance", resp.Performance)
	if resp.Audit != nil {
		o.value("audit", resp.Audit)
	}
	o.value("resources", resp.Resources)
	if resp.Project != nil {
		o.value("project", resp.Project)
	}
	o.close()
	sw.finish()
}

// writeTraceRawStream writes the raw request and response directly from their
// section readers. This path never loads a body into memory: the two protocol
// strings are escaped chunk by chunk straight from the cassette file.
func writeTraceRawStream(w http.ResponseWriter, raw *query.RawTrace) {
	sw := newStreamJSONWriter(w, http.StatusOK)
	o := sw.object()
	o.string("id", raw.ID)
	o.stringReader("request_protocol", raw.Request)
	o.stringReader("response_protocol", raw.Response)
	o.value("header", query.RecordHeaderView{
		Version: raw.Prelude.Header.Version,
		Meta:    raw.Prelude.Header.Meta,
		Layout:  raw.Prelude.Header.Layout,
		Usage:   raw.Prelude.Header.Usage,
	})
	writeSliceField(o, "events", raw.Events)
	o.close()
	sw.finish()
}

// writeObservationStream emits the protocol view without assembling its node
// arrays (or their raw payloads) into one response buffer. The default
// (includeNodes and includeTrees both true) has the full
// observationDetailResponse shape; the per-tab views omit the half the caller
// does not render.
func writeObservationStream(w http.ResponseWriter, payload *query.ObservationDetailResponse, includeNodes, includeTrees bool) {
	sw := newStreamJSONWriter(w, http.StatusOK)
	o := sw.object()
	o.string("id", payload.ID)
	o.value("summary", payload.Summary)
	if includeNodes {
		writeObservationNodeField(o, "nodes", payload.Nodes)
	}
	if includeTrees {
		writeObservationNodeField(o, "request_tree", payload.RequestTree)
		writeObservationNodeField(o, "response_tree", payload.ResponseTree)
	}
	if payload.Usage != nil {
		o.value("usage", payload.Usage)
	}
	if payload.Timings != nil {
		o.value("timings", payload.Timings)
	}
	o.close()
	sw.finish()
}

func writeObservationNodeField(o *jsonObjectWriter, name string, nodes []query.ObservationNodeView) {
	if nodes == nil {
		o.null(name)
		return
	}
	array := o.array(name)
	writeObservationNodes(array, nodes)
	array.close()
}

func writeObservationNodes(array *jsonArrayWriter, nodes []query.ObservationNodeView) {
	for i := range nodes {
		writeObservationNode(array, nodes[i])
	}
}

func writeObservationNode(array *jsonArrayWriter, node query.ObservationNodeView) {
	o := array.object()
	o.string("id", node.ID)
	if node.ParentID != "" {
		o.string("parent_id", node.ParentID)
	}
	o.string("provider_type", node.ProviderType)
	o.string("normalized_type", node.NormalizedType)
	if node.Role != "" {
		o.string("role", node.Role)
	}
	o.string("path", node.Path)
	o.value("index", node.Index)
	if node.Depth != 0 {
		o.value("depth", node.Depth)
	}
	if node.TextPreview != "" {
		o.stringReader("text_preview", strings.NewReader(node.TextPreview))
	}
	if len(node.Raw) > 0 {
		o.raw("raw", node.Raw)
	}
	if len(node.Children) > 0 {
		children := o.array("children")
		writeObservationNodes(children, node.Children)
		children.close()
	}
	o.close()
}

// writeTraceXIRStream emits the XIR audit projection without building one
// giant response buffer. The projection repeats nodes across its section views
// and its flat list, so streaming each node's text and raw bytes keeps the
// server's peak memory proportional to one node rather than the whole view.
func writeTraceXIRStream(w http.ResponseWriter, id string, result *auditpkg.Result) {
	sw := newStreamJSONWriter(w, http.StatusOK)
	o := sw.object()
	o.string("id", id)
	o.value("protocol", result.Protocol)
	o.value("operation", result.Operation)
	o.value("streaming", result.Streaming)
	writeSliceField(o, "warnings", result.Warnings)
	writeSliceField(o, "detections", result.Detections)
	if result.Observation == nil {
		o.null("observation")
	} else {
		observation := o.object("observation")
		writeAuditObservation(observation, result.Observation)
		observation.close()
	}
	o.close()
	sw.finish()
}

func writeAuditObservation(o *jsonObjectWriter, obs *xiraudit.Observation) {
	o.value("protocol", obs.Protocol)
	o.value("operation", obs.Operation)
	if obs.Model != "" {
		o.string("model", obs.Model)
	}
	if obs.Status != "" {
		o.string("status", obs.Status)
	}
	request := o.object("request")
	writeAuditRequestView(request, obs.Request)
	request.close()
	response := o.object("response")
	writeAuditResponseView(response, obs.Response)
	response.close()
	if obs.Usage != nil {
		o.value("usage", obs.Usage)
	}
	if obs.Error != nil {
		errObject := o.object("error")
		writeAuditErrorView(errObject, obs.Error)
		errObject.close()
	}
	writeAuditNodesField(o, "nodes", obs.Nodes)
}

func writeAuditRequestView(o *jsonObjectWriter, view xiraudit.RequestView) {
	if view.Model != "" {
		o.string("model", view.Model)
	}
	if view.Stream {
		o.value("stream", true)
	}
	writeAuditNodesFieldIfAny(o, "instructions", view.Instructions)
	if len(view.Messages) > 0 {
		array := o.array("messages")
		for i := range view.Messages {
			message := array.object()
			node := message.object("node")
			writeAuditNode(node, view.Messages[i].Node)
			node.close()
			writeAuditNodesFieldIfAny(message, "parts", view.Messages[i].Parts)
			message.close()
		}
		array.close()
	}
	writeAuditNodesFieldIfAny(o, "tools", view.Tools)
}

func writeAuditResponseView(o *jsonObjectWriter, view xiraudit.ResponseView) {
	if view.ID != "" {
		o.string("id", view.ID)
	}
	if view.Status != "" {
		o.string("status", view.Status)
	}
	writeAuditNodesFieldIfAny(o, "parts", view.Parts)
	writeAuditNodesFieldIfAny(o, "tool_calls", view.ToolCalls)
	writeAuditNodesFieldIfAny(o, "tool_results", view.ToolResults)
	writeAuditNodesFieldIfAny(o, "reasoning", view.Reasoning)
	writeAuditNodesFieldIfAny(o, "refusals", view.Refusals)
	if view.Usage != nil {
		o.value("usage", view.Usage)
	}
	if view.StopReason != "" {
		o.value("stop_reason", view.StopReason)
	}
	if view.StopDetail != "" {
		o.string("stop_detail", view.StopDetail)
	}
}

func writeAuditErrorView(o *jsonObjectWriter, view *xiraudit.ErrorView) {
	if view.Status != 0 {
		o.value("status", view.Status)
	}
	if view.Type != "" {
		o.string("type", view.Type)
	}
	if view.Code != "" {
		o.string("code", view.Code)
	}
	if view.Message != "" {
		o.string("message", view.Message)
	}
	if view.Param != "" {
		o.string("param", view.Param)
	}
	if len(view.Raw) > 0 {
		o.raw("raw", view.Raw)
	}
}

func writeAuditNodesField(o *jsonObjectWriter, name string, nodes []xiraudit.Node) {
	if nodes == nil {
		o.null(name)
		return
	}
	array := o.array(name)
	for i := range nodes {
		node := array.object()
		writeAuditNode(node, nodes[i])
		node.close()
	}
	array.close()
}

func writeAuditNodesFieldIfAny(o *jsonObjectWriter, name string, nodes []xiraudit.Node) {
	if len(nodes) == 0 {
		return
	}
	writeAuditNodesField(o, name, nodes)
}

func writeAuditNode(o *jsonObjectWriter, node xiraudit.Node) {
	o.string("id", node.ID)
	o.string("section", node.Section)
	o.string("protocol_type", node.ProtocolType)
	o.string("kind", node.Kind)
	if node.Role != "" {
		o.value("role", node.Role)
	}
	if node.Name != "" {
		o.string("name", node.Name)
	}
	if node.ToolCallID != "" {
		o.string("tool_call_id", node.ToolCallID)
	}
	o.string("path", node.Path)
	if node.Text != "" {
		o.stringReader("text", strings.NewReader(node.Text))
	}
	if len(node.Raw) > 0 {
		o.raw("raw", node.Raw)
	}
	if node.Media != nil {
		media := o.object("media")
		if node.Media.Kind != "" {
			media.value("kind", node.Media.Kind)
		}
		if node.Media.URL != "" {
			media.string("url", node.Media.URL)
		}
		if node.Media.MediaType != "" {
			media.string("media_type", node.Media.MediaType)
		}
		if node.Media.Filename != "" {
			media.string("filename", node.Media.Filename)
		}
		media.close()
	}
	if node.IsError {
		o.value("is_error", true)
	}
	o.value("span_start", node.SpanStart)
	o.value("span_end", node.SpanEnd)
	if node.ParentID != "" {
		o.string("parent_id", node.ParentID)
	}
}
