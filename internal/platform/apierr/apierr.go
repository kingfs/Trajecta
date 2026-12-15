// Package apierr is the single error-code registry and envelope writer for the
// data plane and the Monitor. It owns the code -> HTTP status mapping and the
// protocol-specific envelope shape; callers never write a JSON error by hand.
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
	CodeUnauthorized                  Code = "invalid_api_key"
	CodeForbidden                     Code = "forbidden"
	CodeNotFound                      Code = "not_found"
	CodeConflict                      Code = "conflict"
	CodeRateLimited                   Code = "rate_limited"
	CodeModelNotEnabled               Code = "model_not_enabled"
	CodeModelUnknown                  Code = "model_unknown"
	CodeNoSupportingTarget            Code = "no_supporting_target"
	CodeProtocolConversionUnsupported Code = "protocol_conversion_unsupported"
	CodeInvalidEncryptedContent       Code = "invalid_encrypted_content"
	CodeRetryQueueSaturated           Code = "retry_queue_saturated"
	CodeUpstreamError                 Code = "upstream_error"
	CodeUnavailable                   Code = "unavailable"
	CodeInternal                      Code = "internal"
)

type definition struct {
	status  int
	message string
}

var registry = map[Code]definition{
	CodeInvalidRequest:                {http.StatusBadRequest, "invalid request"},
	CodeInvalidRequestBody:            {http.StatusBadRequest, "failed to read request body"},
	CodeRequestTooLarge:               {http.StatusRequestEntityTooLarge, "request body exceeds the configured limit"},
	CodeUnauthorized:                  {http.StatusUnauthorized, "unauthorized"},
	CodeForbidden:                     {http.StatusForbidden, "forbidden"},
	CodeNotFound:                      {http.StatusNotFound, "not found"},
	CodeConflict:                      {http.StatusConflict, "conflict"},
	CodeRateLimited:                   {http.StatusTooManyRequests, "rate limit exceeded"},
	CodeModelNotEnabled:               {http.StatusNotFound, "the model is not enabled for this deployment"},
	CodeModelUnknown:                  {http.StatusNotFound, "no channel serves this model"},
	CodeNoSupportingTarget:            {http.StatusServiceUnavailable, "no upstream can serve this request"},
	CodeProtocolConversionUnsupported: {http.StatusBadRequest, "this request cannot be converted without losing content"},
	CodeInvalidEncryptedContent:       {http.StatusBadRequest, "the encrypted content could not be verified"},
	CodeRetryQueueSaturated:           {http.StatusServiceUnavailable, "proxy overloaded: upstream retry wait queue saturated"},
	CodeUpstreamError:                 {http.StatusBadGateway, "upstream request failed"},
	CodeUnavailable:                   {http.StatusServiceUnavailable, "service unavailable"},
	CodeInternal:                      {http.StatusInternalServerError, "internal error"},
}

func init() {
	// A duplicate definition would be a compile-time map overwrite; a missing
	// one would surface as a 500 for an error the caller meant to describe.
	seen := make(map[string]Code, len(registry))
	for code, def := range registry {
		if def.status < 400 || def.status > 599 {
			panic(fmt.Sprintf("apierr: code %q has a non-error status %d", code, def.status))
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
	if errors.As(err, &apiErr) {
		return apiErr
	}
	return New(CodeInternal).Wrap(err)
}

// All returns a copy of the registry for tests and documentation.
func All() map[Code]int {
	out := make(map[Code]int, len(registry))
	for code, def := range registry {
		out[code] = def.status
	}
	return out
}
