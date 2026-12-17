package httpmonitor

import (
	"bufio"
	"encoding/json"
	"io"
	"net/http"
	"unicode/utf8"
)

// streamJSONWriter writes a JSON response directly to the client through a
// buffered writer. It exists for the trace views, where one string field can be
// the whole recorded response: encoding that value with json.Marshal would
// allocate the complete JSON document a second time, while this writer emits it
// in chunks.
//
// The output is ordinary JSON, so clients keep the same contract. Only the
// transport changes: responses are sent chunked and can be flushed while large
// values are still being written.
type streamJSONWriter struct {
	w       http.ResponseWriter
	bw      *bufio.Writer
	flusher http.Flusher
	err     error
}

func newStreamJSONWriter(w http.ResponseWriter, status int) *streamJSONWriter {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	sw := &streamJSONWriter{w: w, bw: bufio.NewWriterSize(w, 64<<10)}
	if flusher, ok := w.(http.Flusher); ok {
		sw.flusher = flusher
	}
	return sw
}

func (s *streamJSONWriter) Err() error { return s.err }

func (s *streamJSONWriter) flush() {
	if s.err != nil {
		return
	}
	if err := s.bw.Flush(); err != nil {
		s.err = err
		return
	}
	if s.flusher != nil {
		s.flusher.Flush()
	}
}

// finish flushes the buffered bytes after the complete JSON document has been
// written. Handlers call it once at the end.
func (s *streamJSONWriter) finish() {
	s.flush()
}

func (s *streamJSONWriter) writeRaw(p []byte) {
	if s.err != nil || len(p) == 0 {
		return
	}
	if _, err := s.bw.Write(p); err != nil {
		s.err = err
	}
}

func (s *streamJSONWriter) writeValue(v any) {
	if s.err != nil {
		return
	}
	encoded, err := json.Marshal(v)
	if err != nil {
		s.err = err
		return
	}
	s.writeRaw(encoded)
}

func (s *streamJSONWriter) writeString(v string) {
	if s.err != nil {
		return
	}
	encoded, err := json.Marshal(v)
	if err != nil {
		s.err = err
		return
	}
	s.writeRaw(encoded)
}

// object starts a JSON object and returns a writer for its members.
func (s *streamJSONWriter) object() *jsonObjectWriter {
	s.writeRaw([]byte{'{'})
	return &jsonObjectWriter{sw: s}
}

// writeStringReader writes a JSON string whose content is streamed from r. The
// reader is consumed in bounded chunks; no complete copy of the string is
// allocated. A chunk boundary that splits a UTF-8 rune is carried into the next
// chunk instead of corrupting the value.
func (s *streamJSONWriter) writeStringReader(r io.Reader) {
	if s.err != nil {
		return
	}
	s.writeRaw([]byte{'"'})
	chunk := make([]byte, 64<<10)
	out := make([]byte, 0, 64<<10)
	carry := make([]byte, 0, utf8.UTFMax)
	for {
		if s.err != nil {
			return
		}
		n, readErr := r.Read(chunk)
		data := chunk[:n]
		if len(carry) > 0 {
			combined := make([]byte, 0, len(carry)+len(data))
			combined = append(combined, carry...)
			combined = append(combined, data...)
			data = combined
			carry = carry[:0]
		}
		final := readErr != nil
		for len(data) > 0 {
			runeValue, size := utf8.DecodeRune(data)
			if runeValue == utf8.RuneError && size == 1 {
				if !final && !utf8.FullRune(data) {
					carry = append(carry, data...)
					data = nil
					break
				}
				out = appendJSONUnicodeEscape(out, 'u', "fffd")
				data = data[1:]
			} else {
				out = appendJSONRune(out, runeValue)
				data = data[size:]
			}
			if len(out) >= 32<<10 {
				s.writeRaw(out)
				s.flush()
				out = out[:0]
			}
		}
		if readErr != nil {
			if readErr != io.EOF {
				s.err = readErr
				return
			}
			break
		}
	}
	s.writeRaw(out)
	s.writeRaw([]byte{'"'})
}

func appendJSONUnicodeEscape(out []byte, marker byte, hex string) []byte {
	out = append(out, '\\', marker)
	return append(out, hex...)
}

func appendJSONRune(out []byte, r rune) []byte {
	switch r {
	case '"':
		return append(out, '\\', '"')
	case '\\':
		return append(out, '\\', '\\')
	case '\n':
		return append(out, '\\', 'n')
	case '\r':
		return append(out, '\\', 'r')
	case '\t':
		return append(out, '\\', 't')
	case '\b':
		return append(out, '\\', 'b')
	case '\f':
		return append(out, '\\', 'f')
	case '<':
		return appendJSONUnicodeEscape(out, 'u', "003c")
	case '>':
		return appendJSONUnicodeEscape(out, 'u', "003e")
	case '&':
		return appendJSONUnicodeEscape(out, 'u', "0026")
	case '\u2028':
		return appendJSONUnicodeEscape(out, 'u', "2028")
	case '\u2029':
		return appendJSONUnicodeEscape(out, 'u', "2029")
	}
	if r < 0x20 {
		out = appendJSONUnicodeEscape(out, 'u', "00")
		return appendHexByte(out, byte(r))
	}
	var buf [utf8.UTFMax]byte
	n := utf8.EncodeRune(buf[:], r)
	return append(out, buf[:n]...)
}

func appendHexByte(out []byte, value byte) []byte {
	const digits = "0123456789abcdef"
	return append(out, digits[value>>4], digits[value&0xf])
}

type jsonObjectWriter struct {
	sw  *streamJSONWriter
	set bool
}

func (o *jsonObjectWriter) key(name string) {
	if o.set {
		o.sw.writeRaw([]byte{','})
	}
	o.set = true
	o.sw.writeString(name)
	o.sw.writeRaw([]byte{':'})
}

func (o *jsonObjectWriter) value(name string, value any) {
	o.key(name)
	o.sw.writeValue(value)
}

func (o *jsonObjectWriter) string(name, value string) {
	o.key(name)
	o.sw.writeString(value)
}

func (o *jsonObjectWriter) stringReader(name string, reader io.Reader) {
	o.key(name)
	o.sw.writeStringReader(reader)
}

func (o *jsonObjectWriter) raw(name string, value []byte) {
	o.key(name)
	o.sw.writeRaw(value)
}

func (o *jsonObjectWriter) null(name string) {
	o.key(name)
	o.sw.writeRaw([]byte("null"))
}

func (o *jsonObjectWriter) object(name string) *jsonObjectWriter {
	o.key(name)
	o.sw.writeRaw([]byte{'{'})
	return &jsonObjectWriter{sw: o.sw}
}

func (o *jsonObjectWriter) array(name string) *jsonArrayWriter {
	o.key(name)
	o.sw.writeRaw([]byte{'['})
	return &jsonArrayWriter{sw: o.sw}
}

func (o *jsonObjectWriter) close() {
	o.sw.writeRaw([]byte{'}'})
}

type jsonArrayWriter struct {
	sw      *streamJSONWriter
	written bool
}

func (a *jsonArrayWriter) comma() {
	if a.written {
		a.sw.writeRaw([]byte{','})
	}
	a.written = true
}

func (a *jsonArrayWriter) value(value any) {
	a.comma()
	a.sw.writeValue(value)
}

func (a *jsonArrayWriter) object() *jsonObjectWriter {
	a.comma()
	a.sw.writeRaw([]byte{'{'})
	return &jsonObjectWriter{sw: a.sw}
}

func (a *jsonArrayWriter) close() {
	a.sw.writeRaw([]byte{']'})
}
