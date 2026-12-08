package proxy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/kingfs/Trajecta/internal/gateway"
	"github.com/kingfs/Trajecta/internal/netproxy"
	"github.com/kingfs/Trajecta/internal/recorder"
	responsesaudit "github.com/kingfs/Trajecta/internal/responses/audit"
	"github.com/kingfs/Trajecta/internal/responses/chatclient"
	"github.com/kingfs/Trajecta/internal/responses/runtime"
	"github.com/kingfs/Trajecta/internal/router"
	"github.com/kingfs/Trajecta/pkg/llm"
	"github.com/kingfs/Trajecta/pkg/recordfile"
	"github.com/kingfs/Trajecta/pkg/secretmask"
)

const (
	responsesServerChatCompletionsPath      = "/v1/chat/completions"
	responsesServerMaxChatErrorBodyBytes    = 4096
	responsesServerAcceptEncodingNoCompress = "identity"
	responsesEntryMaxCapturedBodyBytes      = 2 << 20
)

type responsesChatCompletionsAdapter struct {
	router          *router.Router
	recorder        *recorder.Recorder
	routingPolicy   string
	httpClient      *http.Client
	auditor         responsesaudit.UpstreamExchangeRecorder
	events          responsesaudit.ExecutionEventRecorder
	secretVault     *secretmask.Vault
	maskRef         *maskerHolder
	irScope         bool
	minimalCassette bool
}

var _ runtime.ChatCompletionsClient = (*responsesChatCompletionsAdapter)(nil)
var _ runtime.ChatCompletionsStreamer = (*responsesChatCompletionsAdapter)(nil)

func (a *responsesChatCompletionsAdapter) ChatCompletion(ctx context.Context, chatReq runtime.ChatCompletionRequest) (runtime.ChatCompletionResponse, error) {
	return a.chatCompletion(ctx, chatReq, nil)
}

func (a *responsesChatCompletionsAdapter) ChatCompletionStream(ctx context.Context, chatReq runtime.ChatCompletionRequest, handle runtime.ChatStreamCallback) (runtime.ChatCompletionResponse, error) {
	chatReq.Stream = true
	return a.chatCompletion(ctx, chatReq, handle)
}

// responsesChatAttempt carries the per-attempt facts the retry loop needs. The
// adapter used to select and call once; the pass-through path retries the next
// candidate on a retryable status, and /v1/responses answered through the local
// runtime now behaves the same way.
type responsesChatAttempt struct {
	targetID       string
	candidateCount int
	retryAfter     *time.Duration
	retryable      bool
}

func (a *responsesChatCompletionsAdapter) chatCompletion(ctx context.Context, chatReq runtime.ChatCompletionRequest, handle runtime.ChatStreamCallback) (runtime.ChatCompletionResponse, error) {
	tried := []string{}
	deadline := time.Now().Add(upstreamRetryBudget)
	retryAttempt := 0
	var lastErr error
	for {
		streamed := false
		wrapped := handle
		if handle != nil {
			wrapped = func(event runtime.ChatStreamEvent) error {
				streamed = true
				return handle(event)
			}
		}
		attempt := &responsesChatAttempt{}
		response, err := a.chatCompletionOnce(ctx, chatReq, wrapped, tried, attempt, &streamed)
		if err == nil {
			return response, nil
		}
		lastErr = err
		if ctx.Err() != nil || !attempt.retryable || !time.Now().Before(deadline) {
			return runtime.ChatCompletionResponse{}, lastErr
		}
		if attempt.targetID != "" {
			tried = append(tried, attempt.targetID)
		}
		if attempt.targetID != "" && attempt.candidateCount > 0 && len(tried) < attempt.candidateCount {
			continue
		}
		// The round is exhausted: back off, give the tried targets one probation
		// probe, and start a new round within the same budget.
		delay := retryDelay(retryAttempt, attempt.retryAfter, deadline)
		if !sleepBeforeRetry(ctx, delay) {
			if ctx.Err() != nil {
				return runtime.ChatCompletionResponse{}, lastErr
			}
			return runtime.ChatCompletionResponse{}, lastErr
		}
		if len(tried) > 0 {
			a.router.ProbeAfterRetry(tried)
		}
		tried = nil
		retryAttempt++
	}
}

func (a *responsesChatCompletionsAdapter) chatCompletionOnce(ctx context.Context, chatReq runtime.ChatCompletionRequest, handle runtime.ChatStreamCallback, triedIDs []string, attempt *responsesChatAttempt, streamed *bool) (runtime.ChatCompletionResponse, error) {
	if a == nil || a.router == nil {
		return runtime.ChatCompletionResponse{}, errors.New("responses chat completions router is required")
	}
	if a.recorder == nil {
		return runtime.ChatCompletionResponse{}, errors.New("responses chat completions recorder is required")
	}
	body, err := json.Marshal(chatReq)
	if err != nil {
		return runtime.ChatCompletionResponse{}, fmt.Errorf("marshal chat completion request: %w", err)
	}
	routeReq, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://trajecta.local"+responsesServerChatCompletionsPath, bytes.NewReader(body))
	if err != nil {
		return runtime.ChatCompletionResponse{}, fmt.Errorf("create chat completion routing request: %w", err)
	}
	routeReq.Header.Set("Content-Type", "application/json")
	applyCorrelationHeaders(routeReq.Header, ctx)

	var selection *router.Selection
	if len(triedIDs) == 0 {
		selection, err = a.router.SelectWithBody(routeReq, body)
	} else {
		selection, err = a.router.SelectWithExclusion(routeReq, body, triedIDs)
	}
	if err != nil {
		if router.SelectionFailureReason(err) == router.SelectionFailureAllTargetsOpen {
			// All candidates are inside their open window. The outer loop may
			// wait it out (up to the retry budget) instead of answering 502 now.
			attempt.retryable = true
			attempt.candidateCount = 1
		}
		return runtime.ChatCompletionResponse{}, err
	}
	attempt.targetID = selection.Target.ID
	attempt.candidateCount = selection.CandidateCount
	// The internal sub-call is the client of the upstream chat endpoint: its
	// "client bytes" are the marshalled chat request before the alias rewrite.
	clientBytes := len(body)
	wireModel := selection.Target.ResolveModelAliasForProtocol(selection.Request.ModelName, string(selection.Request.Protocol))
	aliasApplied := false
	if rewrittenBody, rewritten := gateway.RewriteModelAlias(body, selection.Request.ModelName, wireModel); rewritten {
		body = rewrittenBody
		aliasApplied = true
	}

	// Same split as the pass-through path: the cassette records the original
	// bytes, the upstream gets stand-ins. The routing selection above already
	// used the original body, so routing is unaffected.
	sendBody := body
	var maskedEvents []secretmask.MaskEvent
	if a.maskRef != nil && a.maskRef.m != nil {
		protocol := ""
		if a.irScope {
			protocol = string(selection.Request.Protocol)
		}
		var masked []byte
		var events []secretmask.MaskEvent
		if pm, ok := a.maskRef.m.(gateway.ProtocolMasker); ok && protocol != "" {
			masked, events = pm.MaskWithProtocol(body, protocol)
		} else {
			masked, events = a.maskRef.m.Mask(body)
		}
		if len(events) > 0 {
			sendBody = masked
			maskedEvents = events
		}
	}
	transformLedger := recordfile.TransformLedger{
		ClientBytes: clientBytes,
		WireBytes:   len(sendBody),
		WireSHA256:  recordfile.SHA256Hex(sendBody),
	}
	if aliasApplied {
		transformLedger.Alias = &recordfile.TransformAlias{From: selection.Request.ModelName, To: wireModel}
	}
	if mask := gateway.MaskLedger(maskedEvents); mask != nil {
		transformLedger.Mask = mask
	}

	start := time.Now()
	completed := false
	defer func() {
		if !completed {
			a.router.Release(selection)
		}
	}()

	httpReq, recordReq, err := buildResponsesServerChatRequest(ctx, selection, sendBody)
	if err != nil {
		a.router.Complete(selection, router.Outcome{
			Success:      false,
			StatusCode:   http.StatusInternalServerError,
			DurationMs:   float64(time.Since(start).Milliseconds()),
			Stream:       chatReq.Stream,
			RequestError: true,
		})
		completed = true
		return runtime.ChatCompletionResponse{}, err
	}

	prepareOpts := recorder.PrepareOptions{
		SiteURL:                        selection.Target.Upstream.BaseURL,
		SelectedUpstreamID:             selection.Target.ID,
		SelectedUpstreamProviderPreset: selection.Target.Upstream.ProviderPreset,
		RoutingPolicy:                  a.routingPolicy,
		RoutingScore:                   selection.Score,
		RoutingCandidateCount:          selection.CandidateCount,
		MinimalCassette:                a.minimalCassette,
		WireModel:                      wireModel,
	}
	if metadata, ok := runtime.ModelCallMetadataFromContext(ctx); ok {
		prepareOpts.ExchangeKind = metadata.ExchangeKind
		prepareOpts.ExchangeRole = metadata.ExchangeRole
		prepareOpts.SequenceIndex = metadata.SequenceIndex
		prepareOpts.ResponseID = metadata.ResponseID
		if metadata.ResponseID != "" {
			prepareOpts.ParentExchangeID = "entry:" + metadata.ResponseID
		}
	}
	logInfo, err := a.recorder.PrepareLogFileWithOptionsAndBody(recordReq, prepareOpts, body)
	if err != nil {
		a.router.Complete(selection, router.Outcome{
			Success:      false,
			StatusCode:   http.StatusInternalServerError,
			DurationMs:   float64(time.Since(start).Milliseconds()),
			Stream:       chatReq.Stream,
			RequestError: true,
		})
		completed = true
		return runtime.ChatCompletionResponse{}, fmt.Errorf("prepare chat completion recording: %w", err)
	}
	// The internal sub-call records its own phase breakdown from its own
	// dispatch; it never copies the parent entry exchange's timings.
	logInfo.Header.Meta.PhaseTimings = &recordfile.PhaseTimings{}
	logInfo.Header.Meta.Transform = &transformLedger
	logInfo.Events = append(logInfo.Events, recorder.RecordEvent{
		Type: "routing.selection",
		Time: start,
		Attributes: map[string]interface{}{
			"upstream_id":       selection.Target.ID,
			"provider_preset":   selection.Target.Upstream.ProviderPreset,
			"candidate_count":   selection.CandidateCount,
			"routing_score":     selection.Score,
			"routing_policy":    a.routingPolicy,
			"candidate_targets": selection.Candidates,
		},
	})
	logInfo.Events = append(logInfo.Events, routePlanEventForSelection(routeReq, selection, start, a.routingPolicy, "responses_server"))
	logInfo.Events = append(logInfo.Events, routingDecisionEvents(selection.Decision, start)...)
	logInfo.Events = append(logInfo.Events, secretMaskEvents(maskedEvents, start)...)
	logInfo.MaskAudit = secretMaskAuditRecords(maskedEvents)
	a.recordModelCallEvent(ctx, logInfo, responsesaudit.ExecutionEvent{
		EventType: "response.model_call",
		Phase:     "model_call",
		Status:    "started",
	})

	httpClient := a.httpClient
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	// The default transport reads the request-context override, but an adapter
	// with its own client may not. Apply the channel policy explicitly so both
	// paths agree.
	httpClient = netproxy.ClientWith(httpClient, selection.Target.Upstream.Proxy)
	httpResp, err := httpClient.Do(httpReq)
	if err != nil {
		logInfo.Header.Meta.Error = "send chat completion request: " + err.Error()
		fillResponsesChatPhaseTimings(logInfo, time.Since(start))
		modelCallStatus := responsesModelCallFailureStatus(err)
		if uErr := a.recorder.SubmitLogFile(logInfo); uErr != nil {
			slog.Error("Failed to update responses chat completion log file", "path", logInfo.Path, "err", uErr)
		}
		a.recordModelCallEvent(ctx, logInfo, responsesaudit.ExecutionEvent{
			EventType: "response.model_call",
			Phase:     "model_call",
			Status:    modelCallStatus,
			Message:   "send chat completion request: " + err.Error(),
		})
		a.recordUpstreamExchange(ctx, logInfo, start, time.Now(), 0)
		a.router.Complete(selection, router.Outcome{
			Success:        false,
			StatusCode:     0,
			DurationMs:     float64(time.Since(start).Milliseconds()),
			Stream:         chatReq.Stream,
			ClientCanceled: ctx.Err() != nil,
		})
		completed = true
		attempt.retryable = ctx.Err() == nil && (streamed == nil || !*streamed)
		return runtime.ChatCompletionResponse{}, fmt.Errorf("send chat completion request: %w", err)
	}
	defer httpResp.Body.Close()

	statusCode := httpResp.StatusCode
	var respBody []byte
	var isStream bool
	var chatResp runtime.ChatCompletionResponse
	if handle != nil && statusCode >= 200 && statusCode < 300 && llm.DetectStreamingResponse(httpResp.Header) {
		chatResp, isStream, err = recordResponsesServerChatStreamResponse(logInfo, httpResp, start, handle, a.secretVault)
	} else {
		respBody, isStream, err = recordResponsesServerChatResponse(logInfo, httpResp, start, a.secretVault)
	}
	if err != nil {
		logInfo.Header.Meta.Error = err.Error()
		logInfo.Header.Meta.StatusCode = httpResp.StatusCode
		logInfo.Header.Meta.ContentLength = logInfo.Header.Layout.ResBodyLen
		logInfo.Header.Layout.IsStream = llm.DetectStreamingResponse(httpResp.Header)
		fillResponsesChatPhaseTimings(logInfo, time.Since(start))
		modelCallStatus := responsesModelCallFailureStatus(err)
		if uErr := a.recorder.SubmitLogFile(logInfo); uErr != nil {
			slog.Error("Failed to update responses chat completion log file", "path", logInfo.Path, "err", uErr)
		}
		a.recordModelCallEvent(ctx, logInfo, responsesaudit.ExecutionEvent{
			EventType: "response.model_call",
			Phase:     "model_call",
			Status:    modelCallStatus,
			Message:   err.Error(),
		})
		a.recordUpstreamExchange(ctx, logInfo, start, time.Now(), httpResp.StatusCode)
		a.router.Complete(selection, router.Outcome{
			Success:        false,
			StatusCode:     httpResp.StatusCode,
			DurationMs:     float64(time.Since(start).Milliseconds()),
			TTFTMs:         float64(logInfo.Header.Meta.TTFTMs),
			Stream:         chatReq.Stream,
			ClientCanceled: ctx.Err() != nil,
		})
		completed = true
		attempt.retryable = ctx.Err() == nil && (streamed == nil || !*streamed) && isRetryableStatus(httpResp.StatusCode)
		return runtime.ChatCompletionResponse{}, err
	}

	duration := time.Since(start)
	responseErr := chatCompletionResponseError(statusCode, httpResp.Status, respBody)
	if responseErr == nil && len(respBody) > 0 {
		if isStream {
			chatResp, responseErr = chatclient.AggregateChatCompletionStreamWithCallback(bytes.NewReader(respBody), handle)
		} else {
			if err := json.Unmarshal(respBody, &chatResp); err != nil {
				responseErr = fmt.Errorf("decode chat completion response JSON: %w", err)
			}
		}
	}
	if responseErr != nil {
		logInfo.Header.Meta.Error = responseErr.Error()
	}

	logInfo.Header.Meta.DurationMs = duration.Milliseconds()
	logInfo.Header.Meta.StatusCode = statusCode
	logInfo.Header.Meta.ContentLength = logInfo.Header.Layout.ResBodyLen
	logInfo.Header.Layout.IsStream = isStream
	fillResponsesChatPhaseTimings(logInfo, duration)
	logInfo.Events = append(logInfo.Events, routingOutcomeEvent(selection, statusCode, duration, logInfo.Header.Meta.Error))
	if uErr := a.recorder.SubmitLogFile(logInfo); uErr != nil {
		slog.Error("Failed to update responses chat completion log file", "path", logInfo.Path, "err", uErr)
	}
	modelCallStatus := "completed"
	if responseErr != nil {
		modelCallStatus = "failed"
	}
	a.recordModelCallEvent(ctx, logInfo, responsesaudit.ExecutionEvent{
		EventType: "response.model_call",
		Phase:     "model_call",
		Status:    modelCallStatus,
		Message:   logInfo.Header.Meta.Error,
	})
	a.recordUpstreamExchange(ctx, logInfo, start, start.Add(duration), statusCode)

	a.router.Complete(selection, router.Outcome{
		Success:        responseErr == nil && statusCode >= 200 && statusCode < 300,
		StatusCode:     statusCode,
		DurationMs:     float64(duration.Milliseconds()),
		TTFTMs:         float64(logInfo.Header.Meta.TTFTMs),
		Stream:         chatReq.Stream,
		ClientCanceled: ctx.Err() != nil,
	})
	completed = true
	if responseErr != nil {
		attempt.retryable = ctx.Err() == nil &&
			(streamed == nil || !*streamed) &&
			statusCode > 0 && isRetryableStatus(statusCode)
		if attempt.retryable {
			attempt.retryAfter = parseRetryAfter(httpResp.Header.Get("Retry-After"), time.Now())
		}
		return runtime.ChatCompletionResponse{}, responseErr
	}
	return chatResp, nil
}

// fillResponsesChatPhaseTimings completes the internal model sub-call's phase
// breakdown. Its "request start" is the dispatch (the adapter's own start), so
// there is no queue or route phase to report; TTFTMs is the usage sniffer's
// first-read latency. A zero TTFTMs is indistinguishable from "no byte was
// read", so the first-byte and stream phases stay omitted rather than claiming
// 0 ms.
func fillResponsesChatPhaseTimings(logInfo *recorder.LogInfo, duration time.Duration) {
	if logInfo == nil {
		return
	}
	phase := logInfo.Header.Meta.PhaseTimings
	if phase == nil || logInfo.Header.Meta.TTFTMs <= 0 {
		return
	}
	firstByte := logInfo.Header.Meta.TTFTMs
	phase.FirstByteMs = &firstByte
	phase.UpstreamMs = &firstByte
	stream := int64(0)
	if logInfo.Header.Layout.IsStream {
		stream = duration.Milliseconds() - firstByte
		if stream < 0 {
			stream = 0
		}
	}
	phase.StreamMs = &stream
}

func (a *responsesChatCompletionsAdapter) recordModelCallEvent(ctx context.Context, logInfo *recorder.LogInfo, event responsesaudit.ExecutionEvent) {
	if a == nil || a.events == nil || logInfo == nil {
		return
	}
	requestAuditID, ok := responsesaudit.RequestAuditIDFromContext(ctx)
	if !ok {
		return
	}
	details := map[string]any{
		"request_audit_id": requestAuditID,
		"trace_id":         logInfo.Header.Meta.RequestID,
		"cassette_path":    logInfo.Path,
		"upstream_id":      logInfo.Header.Meta.SelectedUpstreamID,
		"route_target":     logInfo.Header.Meta.SelectedUpstreamBaseURL,
		"model":            logInfo.Header.Meta.Model,
		"endpoint":         logInfo.Header.Meta.Endpoint,
	}
	if logInfo.Header.Meta.StatusCode != 0 {
		details["status_code"] = logInfo.Header.Meta.StatusCode
	}
	if metadata, ok := runtime.ModelCallMetadataFromContext(ctx); ok {
		details["exchange_kind"] = metadata.ExchangeKind
		details["exchange_role"] = metadata.ExchangeRole
		details["sequence_index"] = metadata.SequenceIndex
		if metadata.ResponseID != "" {
			details["response_id"] = metadata.ResponseID
			details["parent_exchange_id"] = "entry:" + metadata.ResponseID
			if event.ResponseID == "" {
				event.ResponseID = metadata.ResponseID
			}
		}
	}
	if event.DetailsJSON != nil {
		for key, value := range event.DetailsJSON {
			details[key] = value
		}
	}
	event.DetailsJSON = details
	if err := a.events.RecordExecutionEvent(context.WithoutCancel(ctx), event); err != nil {
		slog.Error("Failed to record responses model call event", "request_audit_id", requestAuditID, "path", logInfo.Path, "err", err)
		return
	}
	slog.Info("Responses model call event recorded",
		"event_type", event.EventType,
		"phase", event.Phase,
		"status", event.Status,
		"request_audit_id", requestAuditID,
		"trace_id", logInfo.Header.Meta.RequestID,
		"cassette_path", logInfo.Path,
		"upstream_id", logInfo.Header.Meta.SelectedUpstreamID,
		"model", logInfo.Header.Meta.Model,
		"endpoint", logInfo.Header.Meta.Endpoint,
		"status_code", logInfo.Header.Meta.StatusCode,
		"duration_ms", logInfo.Header.Meta.DurationMs,
		"ttft_ms", logInfo.Header.Meta.TTFTMs,
	)
}

func (a *responsesChatCompletionsAdapter) recordUpstreamExchange(ctx context.Context, logInfo *recorder.LogInfo, startedAt time.Time, completedAt time.Time, statusCode int) {
	if a == nil || a.auditor == nil || logInfo == nil {
		return
	}
	requestAuditID, ok := responsesaudit.RequestAuditIDFromContext(ctx)
	if !ok {
		return
	}
	entry := responsesaudit.UpstreamExchange{
		RequestAuditID:   requestAuditID,
		RequestID:        logInfo.Header.Meta.RequestID,
		TraceID:          logInfo.Header.Meta.RequestID,
		CassettePath:     logInfo.Path,
		UpstreamID:       logInfo.Header.Meta.SelectedUpstreamID,
		RouteTarget:      logInfo.Header.Meta.SelectedUpstreamBaseURL,
		Model:            logInfo.Header.Meta.Model,
		Endpoint:         logInfo.Header.Meta.Endpoint,
		StatusCode:       statusCode,
		StartedAt:        startedAt,
		CompletedAt:      completedAt,
		ErrorText:        logInfo.Header.Meta.Error,
		ExchangeID:       logInfo.Header.Meta.ExchangeID,
		ExchangeKind:     logInfo.Header.Meta.ExchangeKind,
		ExchangeRole:     logInfo.Header.Meta.ExchangeRole,
		ParentExchangeID: logInfo.Header.Meta.ParentExchangeID,
		SequenceIndex:    logInfo.Header.Meta.SequenceIndex,
	}
	if metadata, ok := runtime.ModelCallMetadataFromContext(ctx); ok {
		entry.ExchangeKind = metadata.ExchangeKind
		entry.ExchangeRole = metadata.ExchangeRole
		entry.SequenceIndex = metadata.SequenceIndex
		if metadata.ResponseID != "" {
			entry.ResponseID = metadata.ResponseID
			entry.ParentExchangeID = "entry:" + metadata.ResponseID
		}
	}
	if err := a.auditor.RecordUpstreamExchange(context.WithoutCancel(ctx), entry); err != nil {
		slog.Error("Failed to record responses upstream exchange", "request_audit_id", requestAuditID, "path", logInfo.Path, "err", err)
		return
	}
	slog.Info("Responses upstream exchange recorded",
		"request_audit_id", requestAuditID,
		"trace_id", logInfo.Header.Meta.RequestID,
		"cassette_path", logInfo.Path,
		"upstream_id", logInfo.Header.Meta.SelectedUpstreamID,
		"model", logInfo.Header.Meta.Model,
		"endpoint", logInfo.Header.Meta.Endpoint,
		"status_code", statusCode,
		"duration_ms", completedAt.Sub(startedAt).Milliseconds(),
		"ttft_ms", logInfo.Header.Meta.TTFTMs,
	)
}

func (h *Handler) serveLocalResponsesWithBody(w http.ResponseWriter, r *http.Request, body []byte) {
	localHandler, err := h.localResponsesHandler()
	if err != nil {
		slog.Error("Local Responses server unavailable", "path", r.URL.Path, "err", err)
		writeProxyError(w, r, http.StatusBadGateway, "local_responses_unavailable", "Local Responses server unavailable: "+err.Error())
		return
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	r.ContentLength = int64(len(body))

	localReq := r.Clone(r.Context())
	localReq.URL = cloneURL(r.URL)
	localReq.URL.Path = h.localResponsesTargetPath(r.URL.Path)
	localReq.URL.RawPath = ""
	localReq.Body = io.NopCloser(bytes.NewReader(body))
	localReq.ContentLength = int64(len(body))

	entryRecorder, err := h.prepareLocalResponsesEntryRecording(r, body, localReq.URL.Path)
	if err != nil {
		slog.Error("Failed to prepare local Responses entry recording", "path", r.URL.Path, "err", err)
		localHandler.ServeHTTP(w, localReq)
		return
	}

	tee := newResponsesEntryRecordingResponseWriter(w, entryRecorder)
	defer tee.finalize()
	localHandler.ServeHTTP(tee, localReq)
}

func (h *Handler) localResponsesPath(path string) bool {
	if h == nil || h.responsesPath == "" {
		return false
	}
	base := strings.TrimRight(h.responsesPath, "/")
	return path == base || strings.HasPrefix(path, base+"/")
}

func (h *Handler) localResponsesTargetPath(path string) string {
	base := strings.TrimRight(h.responsesPath, "/")
	suffix := strings.TrimPrefix(path, base)
	return "/v1/responses" + suffix
}

type responsesEntryRecorder struct {
	recorder   *recorder.Recorder
	logInfo    *recorder.LogInfo
	startedAt  time.Time
	firstByte  time.Time
	targetPath string
	pipeline   *llm.ResponsePipeline
	bodySample bytes.Buffer
	finalized  bool
}

func (h *Handler) prepareLocalResponsesEntryRecording(r *http.Request, body []byte, targetPath string) (*responsesEntryRecorder, error) {
	if h == nil || h.recorder == nil {
		return nil, errors.New("responses entry recorder is required")
	}
	recordReq := r.Clone(r.Context())
	recordReq.URL = cloneURL(r.URL)
	recordReq.Body = io.NopCloser(bytes.NewReader(body))
	recordReq.ContentLength = int64(len(body))
	recordReq.RequestURI = recordReq.URL.RequestURI()

	startedAt := time.Now()
	logInfo, err := h.recorder.PrepareLogFileWithOptionsAndBody(recordReq, recorder.PrepareOptions{
		SiteURL:         "http://trajecta.local",
		ExchangeKind:    "entry",
		ExchangeRole:    "client_request",
		MinimalCassette: h.cfg.Trace.MinimalCassette,
	}, body)
	if err != nil {
		return nil, err
	}
	logInfo.Events = append(logInfo.Events, recorder.RecordEvent{
		Type:   "responses.entry.target",
		Time:   startedAt,
		Method: r.Method,
		URL:    recordReq.URL.RequestURI(),
		Attributes: map[string]interface{}{
			"target_path": targetPath,
		},
	})
	if event, ok := routePlanEventFromContext(r.Context()); ok {
		logInfo.Events = append(logInfo.Events, event)
	}
	// The entry exchange is the client-visible `/v1/responses` request. Its
	// phase breakdown starts at the entry recording (the local runtime's
	// dispatch) and has no pre-selection queue or routing decision of its own;
	// the internal model sub-call records its own timings separately.
	logInfo.Header.Meta.PhaseTimings = &recordfile.PhaseTimings{}
	// The local runtime answers the same bytes it received, so the ledger says
	// "nothing changed" rather than inventing a transform.
	logInfo.Header.Meta.Transform = &recordfile.TransformLedger{
		ClientBytes: len(body),
		WireBytes:   len(body),
		WireSHA256:  recordfile.SHA256Hex(body),
	}
	return &responsesEntryRecorder{
		recorder:   h.recorder,
		logInfo:    logInfo,
		startedAt:  startedAt,
		targetPath: targetPath,
	}, nil
}

func (r *responsesEntryRecorder) writeHeader(statusCode int, header http.Header) {
	if r == nil || r.logInfo == nil || r.logInfo.File == nil {
		return
	}
	if _, err := r.logInfo.File.Write([]byte("\n")); err != nil {
		r.logInfo.Header.Meta.Error = "write responses entry response separator: " + err.Error()
		return
	}
	status := fmt.Sprintf("%d %s", statusCode, http.StatusText(statusCode))
	headerBuf := bytes.NewBufferString("HTTP/1.1 " + status + "\r\n")
	header.Write(headerBuf)
	headerBuf.WriteString("\r\n")
	n, err := r.logInfo.File.Write(headerBuf.Bytes())
	if err != nil {
		r.logInfo.Header.Meta.Error = "write responses entry response header: " + err.Error()
		return
	}
	r.logInfo.Header.Layout.ResHeaderLen = int64(n)
	r.logInfo.Header.Meta.StatusCode = statusCode
	isStream := llm.DetectStreamingResponse(header)
	r.logInfo.Header.Layout.IsStream = isStream
	r.pipeline = llm.NewResponsePipeline(r.logInfo.Header.Meta.Provider, r.logInfo.Header.Meta.Endpoint, isStream)
}

func (r *responsesEntryRecorder) writeBody(data []byte) {
	if r == nil || r.logInfo == nil || r.logInfo.File == nil || len(data) == 0 {
		return
	}
	if r.firstByte.IsZero() {
		r.firstByte = time.Now()
	}
	if r.logInfo.Header.Meta.TTFTMs <= 0 && !r.startedAt.IsZero() {
		r.logInfo.Header.Meta.TTFTMs = time.Since(r.startedAt).Milliseconds()
	}
	written, err := r.logInfo.File.Write(data)
	if err != nil {
		r.logInfo.Header.Meta.Error = "write responses entry response body: " + err.Error()
		return
	}
	r.logInfo.Header.Layout.ResBodyLen += int64(written)
	if r.pipeline != nil {
		r.pipeline.Feed(data[:written])
		if usage, ok := r.pipeline.Usage(); ok {
			r.logInfo.Header.Usage = recorder.UsageInfo(usage)
		}
	}
	if r.bodySample.Len() < responsesEntryMaxCapturedBodyBytes {
		remaining := responsesEntryMaxCapturedBodyBytes - r.bodySample.Len()
		if remaining > written {
			remaining = written
		}
		_, _ = r.bodySample.Write(data[:remaining])
	}
}

func (r *responsesEntryRecorder) finalize(statusCode int) {
	if r == nil || r.finalized || r.logInfo == nil {
		return
	}
	r.finalized = true
	if r.pipeline != nil {
		r.pipeline.Finalize()
		if usage, ok := r.pipeline.Usage(); ok {
			r.logInfo.Header.Usage = recorder.UsageInfo(usage)
		}
		r.logInfo.Events = append(r.logInfo.Events, r.pipeline.Events()...)
	}
	duration := time.Since(r.startedAt)
	r.logInfo.Header.Meta.DurationMs = duration.Milliseconds()
	r.logInfo.Header.Meta.ContentLength = r.logInfo.Header.Layout.ResBodyLen
	if phase := r.logInfo.Header.Meta.PhaseTimings; phase != nil && !r.firstByte.IsZero() {
		// The local runtime is the entry exchange's upstream, so its dispatch
		// (the recording start) to the first client byte is both the upstream
		// and the first-byte phase; there is no separate queue or route here.
		firstByte := r.firstByte.Sub(r.startedAt).Milliseconds()
		phase.FirstByteMs = &firstByte
		phase.UpstreamMs = &firstByte
		stream := int64(0)
		if r.logInfo.Header.Layout.IsStream {
			stream = duration.Milliseconds() - firstByte
			if stream < 0 {
				stream = 0
			}
		}
		phase.StreamMs = &stream
	}
	if r.logInfo.Header.Meta.StatusCode == 0 {
		r.logInfo.Header.Meta.StatusCode = statusCode
	}
	if responseID := extractResponsesEntryResponseID(r.bodySample.Bytes(), r.logInfo.Header.Layout.IsStream); responseID != "" {
		r.logInfo.Header.Meta.ResponseID = responseID
		if r.logInfo.Header.Meta.ExchangeID == "" {
			r.logInfo.Header.Meta.ExchangeID = "entry:" + responseID
		}
	}
	r.logInfo.Events = append(r.logInfo.Events, recorder.RecordEvent{
		Type:       "responses.entry.completed",
		Time:       r.startedAt.Add(duration),
		Method:     r.logInfo.Header.Meta.Method,
		URL:        r.logInfo.Header.Meta.URL,
		StatusCode: r.logInfo.Header.Meta.StatusCode,
		IsStream:   r.logInfo.Header.Layout.IsStream,
		Attributes: map[string]interface{}{
			"target_path": r.targetPath,
		},
	})
	if err := r.recorder.SubmitLogFile(r.logInfo); err != nil {
		slog.Error("Failed to update local Responses entry recording", "path", r.logInfo.Path, "err", err)
	}
}

func extractResponsesEntryResponseID(body []byte, isStream bool) string {
	if len(body) == 0 {
		return ""
	}
	if !isStream {
		var payload struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(body, &payload); err == nil {
			return strings.TrimSpace(payload.ID)
		}
		return ""
	}
	for _, line := range strings.Split(string(body), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "" || data == "[DONE]" {
			continue
		}
		var event struct {
			Response struct {
				ID string `json:"id"`
			} `json:"response"`
			ID string `json:"id"`
		}
		if err := json.Unmarshal([]byte(data), &event); err != nil {
			continue
		}
		if id := strings.TrimSpace(event.Response.ID); id != "" {
			return id
		}
		if id := strings.TrimSpace(event.ID); strings.HasPrefix(id, "resp_") {
			return id
		}
	}
	return ""
}

type responsesEntryRecordingResponseWriter struct {
	w           http.ResponseWriter
	recorder    *responsesEntryRecorder
	statusCode  int
	wroteHeader bool
}

func newResponsesEntryRecordingResponseWriter(w http.ResponseWriter, recorder *responsesEntryRecorder) *responsesEntryRecordingResponseWriter {
	return &responsesEntryRecordingResponseWriter{
		w:          w,
		recorder:   recorder,
		statusCode: http.StatusOK,
	}
}

func (w *responsesEntryRecordingResponseWriter) Header() http.Header {
	return w.w.Header()
}

func (w *responsesEntryRecordingResponseWriter) WriteHeader(statusCode int) {
	if w.wroteHeader {
		return
	}
	w.wroteHeader = true
	w.statusCode = statusCode
	w.recorder.writeHeader(statusCode, w.w.Header())
	w.w.WriteHeader(statusCode)
}

func (w *responsesEntryRecordingResponseWriter) Write(data []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	n, err := w.w.Write(data)
	if n > 0 {
		w.recorder.writeBody(data[:n])
	}
	return n, err
}

func (w *responsesEntryRecordingResponseWriter) Flush() {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	if flusher, ok := w.w.(http.Flusher); ok {
		flusher.Flush()
	}
}

func (w *responsesEntryRecordingResponseWriter) finalize() {
	if !w.wroteHeader {
		w.recorder.writeHeader(w.statusCode, w.w.Header())
	}
	w.recorder.finalize(w.statusCode)
}

func buildResponsesServerChatRequest(ctx context.Context, selection *router.Selection, body []byte) (*http.Request, *http.Request, error) {
	if selection == nil || selection.Target == nil {
		return nil, nil, errors.New("responses chat completions selection target is required")
	}
	fullURL, err := selection.Target.Upstream.BuildURL(responsesServerChatCompletionsPath)
	if err != nil {
		return nil, nil, fmt.Errorf("build chat completion target URL: %w", err)
	}
	actualReq, err := http.NewRequestWithContext(netproxy.WithResolver(ctx, selection.Target.Upstream.Proxy), http.MethodPost, fullURL, bytes.NewReader(body))
	if err != nil {
		return nil, nil, fmt.Errorf("create chat completion request: %w", err)
	}
	applyResponsesServerChatHeaders(actualReq, selection, body)

	recordURL, err := url.Parse(fullURL)
	if err != nil {
		return nil, nil, fmt.Errorf("parse chat completion target URL: %w", err)
	}
	recordHost := recordURL.Host
	recordURL.Scheme = ""
	recordURL.Host = ""
	recordReq := actualReq.Clone(ctx)
	recordReq.Body = io.NopCloser(bytes.NewReader(body))
	recordReq.URL = recordURL
	recordReq.Host = recordHost
	recordReq.RequestURI = recordURL.RequestURI()
	recordReq.ContentLength = int64(len(body))
	return actualReq, recordReq, nil
}

func applyResponsesServerChatHeaders(req *http.Request, selection *router.Selection, body []byte) {
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept-Encoding", responsesServerAcceptEncodingNoCompress)
	if len(body) > 0 {
		req.ContentLength = int64(len(body))
	}
	selection.Target.Upstream.ApplyAuthHeaders(req.Header)
	applyCorrelationHeaders(req.Header, req.Context())
}

func applyCorrelationHeaders(dst http.Header, ctx context.Context) {
	headers, ok := responsesaudit.CorrelationHeadersFromContext(ctx)
	if !ok {
		return
	}
	for key, values := range headers {
		dst.Del(key)
		for _, value := range values {
			dst.Add(key, value)
		}
	}
}

func recordResponsesServerChatResponse(logInfo *recorder.LogInfo, resp *http.Response, startedAt time.Time, vault *secretmask.Vault) ([]byte, bool, error) {
	if logInfo == nil || logInfo.File == nil {
		return nil, false, errors.New("responses chat completions log file is required")
	}
	sniffer, isStream, restorer, err := responsesServerChatResponseSniffer(logInfo, resp, startedAt, vault)
	if err != nil {
		return nil, false, err
	}
	respBody, readErr := io.ReadAll(sniffer)
	closeErr := sniffer.Close()
	recordSecretRestored(logInfo, restorer, startedAt)
	if readErr != nil {
		return respBody, isStream, fmt.Errorf("read chat completion response body: %w", readErr)
	}
	if closeErr != nil {
		return respBody, isStream, fmt.Errorf("close chat completion response body: %w", closeErr)
	}
	return respBody, isStream, nil
}

// recordSecretRestored notes on the cassette how many stand-ins the response
// carried. It runs even when reading or closing failed, because the restore has
// already happened by then and the trace is more useful with the count than
// without it.
func recordSecretRestored(logInfo *recorder.LogInfo, restorer *secretmask.Restorer, at time.Time) {
	if logInfo == nil || restorer == nil || restorer.Restored() == 0 {
		return
	}
	logInfo.Events = append(logInfo.Events, secretRestoredEvent(restorer.Restored(), at))
}

func recordResponsesServerChatStreamResponse(logInfo *recorder.LogInfo, resp *http.Response, startedAt time.Time, handle runtime.ChatStreamCallback, vault *secretmask.Vault) (runtime.ChatCompletionResponse, bool, error) {
	if logInfo == nil || logInfo.File == nil {
		return runtime.ChatCompletionResponse{}, false, errors.New("responses chat completions log file is required")
	}
	sniffer, isStream, restorer, err := responsesServerChatResponseSniffer(logInfo, resp, startedAt, vault)
	if err != nil {
		return runtime.ChatCompletionResponse{}, false, err
	}
	chatResp, readErr := chatclient.AggregateChatCompletionStreamWithCallback(sniffer, handle)
	closeErr := sniffer.Close()
	recordSecretRestored(logInfo, restorer, startedAt)
	if readErr != nil {
		return runtime.ChatCompletionResponse{}, isStream, readErr
	}
	if closeErr != nil {
		return runtime.ChatCompletionResponse{}, isStream, fmt.Errorf("close chat completion response body: %w", closeErr)
	}
	return chatResp, isStream, nil
}

func responsesServerChatResponseSniffer(logInfo *recorder.LogInfo, resp *http.Response, startedAt time.Time, vault *secretmask.Vault) (*gateway.UsageSniffer, bool, *secretmask.Restorer, error) {
	if _, err := logInfo.File.Write([]byte("\n")); err != nil {
		return nil, false, nil, fmt.Errorf("write chat completion response separator: %w", err)
	}
	headerBuf := bytes.NewBufferString(fmt.Sprintf("%s %s\r\n", resp.Proto, resp.Status))
	resp.Header.Write(headerBuf)
	headerBuf.WriteString("\r\n")
	nHead, err := logInfo.File.Write(headerBuf.Bytes())
	if err != nil {
		return nil, false, nil, fmt.Errorf("write chat completion response header: %w", err)
	}
	logInfo.Header.Layout.ResHeaderLen = int64(nHead)

	isStream := llm.DetectStreamingResponse(resp.Header)
	// The restorer goes underneath the sniffer for the same reason as on the
	// pass-through path: the sniffer writes what it read to the cassette.
	respBody := resp.Body
	var restorer *secretmask.Restorer
	if vault != nil {
		restorer = secretmask.NewRestorer(resp.Body, vault)
		respBody = restorer
	}
	return &gateway.UsageSniffer{
		Source:      respBody,
		File:        logInfo.File,
		Count:       &logInfo.Header.Layout.ResBodyLen,
		Usage:       &logInfo.Usage,
		RecordUsage: &logInfo.Header.Usage,
		Pipeline:    llm.NewResponsePipeline(logInfo.Header.Meta.Provider, logInfo.Header.Meta.Endpoint, isStream),
		Events:      &logInfo.Events,
		Start:       startedAt,
		TTFTMs:      &logInfo.Header.Meta.TTFTMs,
	}, isStream, restorer, nil
}

func chatCompletionResponseError(statusCode int, status string, body []byte) error {
	if statusCode >= 200 && statusCode <= 299 {
		return nil
	}
	errorBody := body
	truncated := len(errorBody) > responsesServerMaxChatErrorBodyBytes
	if truncated {
		errorBody = errorBody[:responsesServerMaxChatErrorBodyBytes]
	}
	return chatclient.HTTPError{
		StatusCode:    statusCode,
		Status:        status,
		Body:          string(errorBody),
		BodyTruncated: truncated,
	}
}

func responsesModelCallFailureStatus(err error) string {
	if errors.Is(err, context.Canceled) {
		return "cancelled"
	}
	return "failed"
}

func cloneURL(in *url.URL) *url.URL {
	if in == nil {
		return &url.URL{}
	}
	out := *in
	return &out
}
