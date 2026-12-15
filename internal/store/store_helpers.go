// Shared scan, time, SQL-text and filter helper functions, moved verbatim from store.go.

package store

import (
	"database/sql"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

func dedupeNonEmptyStrings(values []string) []string {
	out := make([]string, 0, len(values))
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		out = append(out, value)
	}
	return out
}

func chunkStrings(values []string, size int) [][]string {
	if size <= 0 || len(values) == 0 {
		return nil
	}
	out := make([][]string, 0, (len(values)+size-1)/size)
	for start := 0; start < len(values); start += size {
		end := start + size
		if end > len(values) {
			end = len(values)
		}
		out = append(out, values[start:end])
	}
	return out
}

func stringArgs(values []string) []any {
	args := make([]any, 0, len(values))
	for _, value := range values {
		args = append(args, value)
	}
	return args
}

func defaultJSON(value string, fallback string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return fallback
	}
	return value
}

func timeParse(v string) (time.Time, error) {
	for _, layout := range []string{
		timeLayout,
		time.RFC3339Nano,
		"2006-01-02 15:04:05.999999999 -0700 MST",
		"2006-01-02 15:04:05 -0700 MST",
	} {
		if parsed, err := time.Parse(layout, v); err == nil {
			return parsed, nil
		}
	}
	return time.Parse(timeLayout, v)
}

func timeParseValue(v any) (time.Time, error) {
	switch value := v.(type) {
	case time.Time:
		return value, nil
	case sql.NullTime:
		if !value.Valid {
			return time.Time{}, nil
		}
		return value.Time, nil
	case sql.NullString:
		if !value.Valid || strings.TrimSpace(value.String) == "" {
			return time.Time{}, nil
		}
		return timeParse(value.String)
	case string:
		return timeParse(value)
	case []byte:
		return timeParse(string(value))
	case nil:
		return time.Time{}, nil
	default:
		return timeParse(fmt.Sprint(value))
	}
}

func timeParseNullableValue(v any) (time.Time, error) {
	switch value := v.(type) {
	case nil:
		return time.Time{}, nil
	case sql.NullTime:
		if !value.Valid {
			return time.Time{}, nil
		}
		return value.Time, nil
	case sql.NullString:
		if !value.Valid || strings.TrimSpace(value.String) == "" {
			return time.Time{}, nil
		}
		return timeParse(value.String)
	case string:
		if strings.TrimSpace(value) == "" {
			return time.Time{}, nil
		}
		return timeParse(value)
	case []byte:
		if strings.TrimSpace(string(value)) == "" {
			return time.Time{}, nil
		}
		return timeParse(string(value))
	default:
		return timeParseValue(v)
	}
}

func nullableTime(v time.Time) any {
	if v.IsZero() {
		return nil
	}
	return v
}

func boolValue(v any) bool {
	switch value := v.(type) {
	case bool:
		return value
	case int:
		return value != 0
	case int64:
		return value != 0
	case int32:
		return value != 0
	case []byte:
		return boolValue(string(value))
	case string:
		switch strings.ToLower(strings.TrimSpace(value)) {
		case "1", "t", "true", "yes":
			return true
		default:
			return false
		}
	default:
		return false
	}
}

// sanitizeDBText drops bytes that Postgres rejects in a text column. A cassette
// is a byte-for-byte copy of what the upstream and the client exchanged, so a
// recorded header value can contain a NUL byte (0x00) or invalid UTF-8; storing
// it verbatim fails the whole statement, and one such recording must not abort
// the entire index sync. NUL has no valid use in text, and invalid sequences
// carry no information that survives the database, so both are removed.
func sanitizeDBText(value string) string {
	if utf8.ValidString(value) && !strings.ContainsRune(value, 0) {
		return value
	}
	return strings.ToValidUTF8(strings.ReplaceAll(value, "\x00", ""), "")
}

func splitProviders(value string) []string {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	parts := strings.Split(value, ",")
	seen := map[string]struct{}{}
	var providers []string
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if _, ok := seen[part]; ok {
			continue
		}
		seen[part] = struct{}{}
		providers = append(providers, part)
	}
	sort.Strings(providers)
	return providers
}

func andSQL(left string, right string) string {
	left = strings.TrimSpace(left)
	right = strings.TrimSpace(right)
	switch {
	case left == "":
		return right
	case right == "":
		return left
	default:
		return "(" + left + ") AND (" + right + ")"
	}
}

func placeholders(count int) string {
	if count <= 0 {
		return ""
	}
	return strings.TrimRight(strings.Repeat("?,", count), ",")
}

// claimRowLockSQL is the locking clause of a task claim's row-selecting subquery.
// Postgres takes the selected rows with FOR UPDATE SKIP LOCKED, which is what
// makes two claimers pick disjoint jobs; SQLite has no row locks, so its claim
// relies on the database write lock and the status predicate in the outer UPDATE.
func (s *Store) claimRowLockSQL() string {
	if s != nil && s.driver == "postgres" {
		return "\n\t\t\tFOR UPDATE SKIP LOCKED"
	}
	return ""
}

func scanCountItems(rows *sql.Rows) ([]CountItem, error) {
	var out []CountItem
	for rows.Next() {
		var item CountItem
		if err := rows.Scan(&item.Label, &item.Count); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func textPreview(text string, limit int) string {
	text = sqlSafeText(text)
	if limit <= 0 || len(text) <= limit {
		return text
	}
	cut := 0
	for idx := range text {
		if idx > limit {
			break
		}
		cut = idx
	}
	if cut == 0 {
		return ""
	}
	return text[:cut]
}

// sqlSafeText makes a value storable in a Postgres text column.
//
// Invalid UTF-8 is replaced with U+FFFD, and so is a NUL byte, because Postgres
// refuses to store one at all: `INSERT ... VALUES (E'a\000b')` fails with
// `invalid byte sequence for encoding "UTF8": 0x00`. A request body or an
// upstream error body can carry a NUL, and the values derived from them - the
// model, the error text, a semantic node's text - then failed the insert that
// records the trace, so the trace was lost rather than stored with one odd
// character.
func sqlSafeText(text string) string {
	text = strings.ToValidUTF8(text, "\uFFFD")
	if strings.IndexByte(text, 0) < 0 {
		return text
	}
	return strings.ReplaceAll(text, "\x00", "\uFFFD")
}

// sqlSafeBytes makes a JSON document storable in a Postgres jsonb column.
//
// A raw NUL is replaced first, then the JSON escape json.Marshal emits for one:
// Postgres rejects that too (`unsupported Unicode escape sequence: \u0000 cannot
// be converted to text`), and replacing only the raw byte missed every NUL that
// reached a jsonb column, because encoding a Go string turns it into `\u0000`
// before the store ever sees the bytes. A literal backslash is escaped as `\\`,
// so a `u0000` is a NUL escape only when the run of backslashes before it is
// odd; an even run means the text after it is literal.
func sqlSafeBytes(data []byte) []byte {
	if len(data) == 0 {
		return data
	}
	data = []byte(sqlSafeText(string(data)))
	out := make([]byte, 0, len(data))
	for i := 0; i < len(data); {
		if data[i] != '\\' {
			out = append(out, data[i])
			i++
			continue
		}
		run := 0
		for i+run < len(data) && data[i+run] == '\\' {
			run++
		}
		if run%2 == 1 && i+run+5 <= len(data) && string(data[i+run:i+run+5]) == "u0000" {
			out = append(out, data[i:i+run]...)
			out = append(out, "uFFFD"...)
			i += run + 5
			continue
		}
		out = append(out, data[i:i+run]...)
		i += run
	}
	return out
}

func classifySystemTransportError(errorText string, statusCode int) string {
	text := strings.ToLower(strings.TrimSpace(errorText))
	switch {
	case strings.Contains(text, "broken pipe") || strings.Contains(text, "client disconnected") || strings.Contains(text, "connection reset by peer"):
		return "client_disconnect"
	case strings.Contains(text, "timeout") || strings.Contains(text, "timed out") || strings.Contains(text, "deadline exceeded"):
		return "timeout"
	case strings.Contains(text, "goaway"):
		return "http2_goaway"
	case statusCode >= 500:
		return "upstream_5xx"
	default:
		return "transport_error"
	}
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

func escapeLike(value string) string {
	value = strings.ReplaceAll(value, `\`, `\\`)
	value = strings.ReplaceAll(value, `%`, `\%`)
	value = strings.ReplaceAll(value, `_`, `\_`)
	return value
}

func normalizePage(page int, pageSize int) (int, int) {
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = 50
	}
	if pageSize > 200 {
		pageSize = 200
	}
	return page, pageSize
}

func totalPages(total int, pageSize int) int {
	if total <= 0 || pageSize <= 0 {
		return 0
	}
	return int(math.Ceil(float64(total) / float64(pageSize)))
}
