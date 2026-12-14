package store

import (
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// TraceCursor is the keyset position of a trace list: the row's recorded_at
// plus its trace id, which is unique and therefore makes the ordering total.
// A cursor page is answered with a WHERE predicate, never with OFFSET: the
// offset of the hundredth page was a full scan of every preceding row.
type TraceCursor struct {
	RecordedAt time.Time
	TraceID    string
}

// EncodeCursor serialises the position for the next_cursor field.
func EncodeCursor(cursor TraceCursor) string {
	if cursor.RecordedAt.IsZero() || cursor.TraceID == "" {
		return ""
	}
	raw := strconv.FormatInt(cursor.RecordedAt.UTC().UnixNano(), 10) + ":" + cursor.TraceID
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

// DecodeCursor parses next_cursor. An empty value means "first page".
func DecodeCursor(value string) (TraceCursor, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return TraceCursor{}, nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil {
		return TraceCursor{}, fmt.Errorf("invalid cursor: %w", err)
	}
	parts := strings.SplitN(string(raw), ":", 2)
	if len(parts) != 2 || parts[1] == "" {
		return TraceCursor{}, fmt.Errorf("invalid cursor payload")
	}
	nanos, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		return TraceCursor{}, fmt.Errorf("invalid cursor timestamp: %w", err)
	}
	return TraceCursor{RecordedAt: time.Unix(0, nanos).UTC(), TraceID: parts[1]}, nil
}
