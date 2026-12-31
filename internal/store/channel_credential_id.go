package store

import (
	"errors"
	"fmt"
	"strings"
	"unicode"
)

// ChannelCredentialValidationError reports invalid caller input to the channel
// credential store, as opposed to an SQL or secret-encryption failure. Its
// message is safe to return to a management caller and never contains an API
// key value.
type ChannelCredentialValidationError struct {
	Field   string
	Message string
}

func (e *ChannelCredentialValidationError) Error() string {
	if e == nil {
		return ""
	}
	if strings.TrimSpace(e.Message) != "" {
		return e.Message
	}
	if strings.TrimSpace(e.Field) != "" {
		return fmt.Sprintf("invalid channel credential %s", e.Field)
	}
	return "invalid channel credential input"
}

// IsChannelCredentialValidationError reports whether err is or wraps a
// ChannelCredentialValidationError. Monitor uses it to answer 4xx for invalid
// input while leaving storage and decryption failures as 5xx.
func IsChannelCredentialValidationError(err error) bool {
	var target *ChannelCredentialValidationError
	return errors.As(err, &target)
}

func newChannelCredentialValidationError(field, message string) error {
	return &ChannelCredentialValidationError{Field: field, Message: message}
}

// reservedChannelCredentialIDs collide with the synthesized primary key id or
// with the credentials/order sub-route of the Monitor API. A real extra key
// must never use either spelling.
func reservedChannelCredentialID(id string) bool {
	switch strings.ToLower(strings.TrimSpace(id)) {
	case "default", "order":
		return true
	default:
		return false
	}
}

// ValidateChannelCredentialID enforces the identifier shape the HTTP route,
// route-target string and audit query fields can represent unambiguously. The
// API generates UUIDs; only imported or direct store callers can supply another
// spelling, and bundle import remaps invalid ids to a fresh UUID.
func ValidateChannelCredentialID(id string) error {
	if strings.TrimSpace(id) == "" {
		return newChannelCredentialValidationError("credential_id", "channel credential id is required")
	}
	if id != strings.TrimSpace(id) {
		return newChannelCredentialValidationError("credential_id", fmt.Sprintf("channel credential id %q has leading or trailing whitespace", id))
	}
	if reservedChannelCredentialID(id) {
		return newChannelCredentialValidationError("credential_id", fmt.Sprintf("channel credential id %q is reserved", id))
	}
	if id == "." || id == ".." {
		return newChannelCredentialValidationError("credential_id", fmt.Sprintf("channel credential id %q is a path segment", id))
	}
	for _, r := range id {
		if unicode.IsControl(r) || unicode.IsSpace(r) {
			return newChannelCredentialValidationError("credential_id", fmt.Sprintf("channel credential id %q contains whitespace or control characters", id))
		}
		switch r {
		case '/', '\\', ':':
			return newChannelCredentialValidationError("credential_id", fmt.Sprintf("channel credential id %q contains a path or route-target separator", id))
		}
	}
	return nil
}
