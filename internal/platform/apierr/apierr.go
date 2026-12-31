// Package apierr is the single error-code registry and envelope writer for the
// data plane and the Monitor. It owns the code -> HTTP status mapping and the
// protocol-specific envelope shape; callers never write a JSON error by hand.
//
// The registry contains every code a client can currently receive from the
// proxy (including the legacy codes that predate this package), plus the
// Monitor's generic codes. Removing or renaming a code is a breaking API
// change even when it looks internal.
package apierr

import (
	"errors"
	"fmt"
	"net/http"
)

// Code is a stable, client-visible identifier. Never rename one without a
// deprecation window: SDKs branch on it.
type Code string

const (
	CodeInvalidRequest                Code = "invalid_request"
	CodeInvalidRequestBody            Code = "invalid_request_body"
	CodeRequestTooLarge               Code = "request_body_too_large"
	CodeMissingModel                  Code = "missing_model"
	CodeModelNotFound                 Code = "model_not_found"
	CodeUnauthorized                  Code = "invalid_api_key"
	CodeForbidden                     Code = "forbidden"
	CodeModelNotAllowed               Code = "model_not_allowed"
	CodeNotFound                      Code = "not_found"
	CodeConflict                      Code = "conflict"
	CodeRateLimited                   Code = "rate_limited"
	CodeModelNotEnabled               Code = "model_not_enabled"
	CodeModelUnknown                  Code = "model_unknown"
	CodeNoSupportingTarget            Code = "no_supporting_target"
	CodeAllTargetsOpen                Code = "all_targets_open"
	CodeAllTargetsExcluded            Code = "all_targets_excluded"
	CodeAllCredentialsQuotaExhausted  Code = "all_credentials_quota_exhausted"
	CodeNilRequest                    Code = "nil_request"
	CodeUnknown                       Code = "unknown"
	CodeProtocolConversionUnsupported Code = "protocol_conversion_unsupported"
	CodeInvalidEncryptedContent       Code = "invalid_encrypted_content"
	CodeRetryQueueSaturated           Code = "retry_queue_saturated"
	CodeUpstreamError                 Code = "upstream_error"
	CodeLocalResponsesUnavailable     Code = "local_responses_unavailable"
	CodeUnavailable                   Code = "unavailable"
	CodeInternal                      Code = "internal"
	CodeInternalError                 Code = "internal_error"
	CodeProxyError                    Code = "proxy_error"
	CodeProxyNotConfigured            Code = "proxy_not_configured"
	CodeChaosInjected                 Code = "chaos_injected"

	// Monitor/admin-surface codes. `unauthorized` is the Monitor's legacy
	// status-derived 401 code; it is distinct from the proxy's `invalid_api_key`.
	CodeMonitorUnauthorized Code = "unauthorized"
	CodeMethodNotAllowed    Code = "method_not_allowed"
	CodeBadGateway          Code = "bad_gateway"
	CodeGatewayTimeout      Code = "gateway_timeout"
)

type definition struct {
	status  int
	message string
}

var registry = map[Code]definition{
	CodeInvalidRequest:     {http.StatusBadRequest, "invalid request"},
	CodeInvalidRequestBody: {http.StatusBadRequest, "failed to read request body"},
	CodeRequestTooLarge:    {http.StatusRequestEntityTooLarge, "request body exceeds the configured limit"},
	CodeMissingModel:       {http.StatusBadRequest, "missing model name"},
	CodeModelNotFound:      {http.StatusNotFound, "the model is not known to this proxy"},
	CodeUnauthorized:       {http.StatusUnauthorized, "unauthorized"},
	CodeForbidden:          {http.StatusForbidden, "forbidden"},
	CodeModelNotAllowed:    {http.StatusForbidden, "the model is not allowed for this API token"},
	CodeNotFound:           {http.StatusNotFound, "not found"},
	CodeConflict:           {http.StatusConflict, "conflict"},
	CodeRateLimited:        {http.StatusTooManyRequests, "rate limit exceeded"},
	CodeModelNotEnabled:    {http.StatusNotFound, "the model is not enabled for this deployment"},
	CodeModelUnknown:       {http.StatusNotFound, "no channel serves this model"},
	// The proxy has always answered an unroutable request with 502, not 503;
	// keeping the documented status avoids a silent contract change on wiring.
	CodeNoSupportingTarget:            {http.StatusBadGateway, "no upstream can serve this request"},
	CodeAllTargetsOpen:                {http.StatusBadGateway, "all upstream targets are in an open circuit"},
	CodeAllTargetsExcluded:            {http.StatusBadGateway, "no upstream target remains after exclusions"},
	CodeAllCredentialsQuotaExhausted:  {http.StatusTooManyRequests, "every key of the selected channel is in a quota cooldown"},
	CodeNilRequest:                    {http.StatusBadGateway, "selection received an empty request"},
	CodeUnknown:                       {http.StatusBadGateway, "selection failed without a specific reason"},
	CodeProtocolConversionUnsupported: {http.StatusBadRequest, "this request cannot be converted without losing content"},
	CodeInvalidEncryptedContent:       {http.StatusBadRequest, "the encrypted content could not be verified"},
	CodeRetryQueueSaturated:           {http.StatusServiceUnavailable, "proxy overloaded: upstream retry wait queue saturated"},
	CodeUpstreamError:                 {http.StatusBadGateway, "upstream request failed"},
	CodeLocalResponsesUnavailable:     {http.StatusBadGateway, "local Responses runtime is unavailable"},
	CodeUnavailable:                   {http.StatusServiceUnavailable, "service unavailable"},
	CodeInternal:                      {http.StatusInternalServerError, "internal error"},
	CodeInternalError:                 {http.StatusInternalServerError, "proxy internal error"},
	CodeProxyError:                    {http.StatusInternalServerError, "proxy error"},
	CodeProxyNotConfigured:            {http.StatusServiceUnavailable, "proxy handler is not configured"},
	// chaos_injected takes the configured chaos rule's status; 500 is the
	// documented default when the rule does not set one.
	CodeChaosInjected:       {http.StatusInternalServerError, "fault injected by chaos rule"},
	CodeMonitorUnauthorized: {http.StatusUnauthorized, "authentication required"},
	CodeMethodNotAllowed:    {http.StatusMethodNotAllowed, "method not allowed"},
	CodeBadGateway:          {http.StatusBadGateway, "bad gateway"},
	CodeGatewayTimeout:      {http.StatusGatewayTimeout, "gateway timeout"},
}

func init() {
	// A duplicate definition would be a compile-time map overwrite; a missing
	// one would surface as a 500 for an error the caller meant to describe.
	seen := make(map[string]Code, len(registry))
	for code, def := range registry {
		if def.status < 400 || def.status > 599 {
			panic(fmt.Sprintf("apierr: code %q has a non-error status %d", code, def.status))
		}
		if def.message == "" {
			panic(fmt.Sprintf("apierr: code %q has an empty default message", code))
		}
		if _, ok := seen[def.message]; ok {
			panic(fmt.Sprintf("apierr: code %q duplicates message %q", code, def.message))
		}
		seen[def.message] = code
	}
}

// Error is the transport-neutral error value handlers return.
type Error struct {
	Code    Code
	Status  int
	Message string
	Details map[string]any
	cause   error
}

// New builds an Error from the registry; an unknown code falls back to
// internal so no caller can invent an unmapped status.
func New(code Code) *Error {
	def, ok := registry[code]
	if !ok {
		def = registry[CodeInternal]
		code = CodeInternal
	}
	return &Error{Code: code, Status: def.status, Message: def.message}
}

// WithMessage overrides the registry message (for a specific cause).
func (e *Error) WithMessage(message string) *Error {
	e.Message = message
	return e
}

// WithStatus overrides the registry status for the two codes whose status is
// contextual: rate_limited (429 for a full bucket, 503 when the wait queue is
// saturated) and chaos_injected (the chaos rule's status). An invalid status
// is ignored rather than producing a malformed HTTP response.
func (e *Error) WithStatus(status int) *Error {
	if status >= 400 && status <= 599 {
		e.Status = status
	}
	return e
}

// WithDetails attaches machine-readable fields (never human prose).
func (e *Error) WithDetails(details map[string]any) *Error {
	e.Details = details
	return e
}

// Wrap records an internal cause for logs without exposing it to the client.
func (e *Error) Wrap(cause error) *Error {
	e.cause = cause
	return e
}

func (e *Error) Error() string {
	if e == nil {
		return "<nil>"
	}
	return string(e.Code) + ": " + e.Message
}

func (e *Error) Unwrap() error { return e.cause }

// StatusOf returns the HTTP status for a code, 500 for an unknown one.
func StatusOf(code Code) int {
	if def, ok := registry[code]; ok {
		return def.status
	}
	return http.StatusInternalServerError
}

// From normalises any error to an *Error. A non-apierr error becomes internal
// with the original message hidden from the client.
func From(err error) *Error {
	if err == nil {
		return nil
	}
	var apiErr *Error
	if errors.As(err, &apiErr) && apiErr != nil {
		return apiErr
	}
	return New(CodeInternal).Wrap(err)
}

// effectiveStatus guards the envelope writer against an Error built by a
// caller that bypassed New: net/http panics on WriteHeader(0) and a status
// outside 4xx/5xx would produce a response no client contract describes.
func (e *Error) effectiveStatus() int {
	if e == nil || e.Status < 400 || e.Status > 599 {
		return http.StatusInternalServerError
	}
	return e.Status
}

// All returns a copy of the registry for tests and documentation.
func All() map[Code]int {
	out := make(map[Code]int, len(registry))
	for code, def := range registry {
		out[code] = def.status
	}
	return out
}
