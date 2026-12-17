package cassette

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/kingfs/Trajecta/pkg/recordfile"
)

// Section names one of the four HTTP sections of a recorded cassette. The
// prelude's layout carries the section lengths, so a caller can open one
// section as a stream without loading the whole recording.
type Section uint8

const (
	// SectionRequestFull is the raw request (headers and body).
	SectionRequestFull Section = iota
	// SectionRequestBody is the raw request body.
	SectionRequestBody
	// SectionResponseFull is the raw response (headers and body).
	SectionResponseFull
	// SectionResponseBody is the raw response body.
	SectionResponseBody
)

func (s Section) String() string {
	switch s {
	case SectionRequestFull:
		return "request"
	case SectionRequestBody:
		return "request_body"
	case SectionResponseFull:
		return "response"
	case SectionResponseBody:
		return "response_body"
	default:
		return fmt.Sprintf("section(%d)", uint8(s))
	}
}

// Source is the unified read entry point for one recorded cassette. It reads
// the prelude once and then opens request/response sections directly from the
// file, so callers that only need metadata never read a body and callers that
// stream a body never load the whole recording.
//
// A Source holds no open file descriptor: every OpenSection opens a fresh
// reader over the same path and closes it when the caller closes the reader.
// That makes a Source safe to share across concurrent requests.
type Source struct {
	path    string
	prelude *recordfile.ParsedPrelude
	size    int64
}

// OpenTrace opens one cassette and reads only its prelude. The configured root
// (see Configure) is enforced before the file is opened.
func OpenTrace(path string) (*Source, error) {
	if err := Shared().checkPath(path); err != nil {
		return nil, err
	}
	prelude, err := recordfile.ReadPreludeFile(path)
	if err != nil {
		return nil, fmt.Errorf("open cassette %s: %w", path, err)
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("stat cassette %s: %w", path, err)
	}
	return &Source{path: path, prelude: prelude, size: info.Size()}, nil
}

// Path is the on-disk path of the recording.
func (s *Source) Path() string {
	if s == nil {
		return ""
	}
	return s.path
}

// Prelude returns the parsed prelude. Callers must not mutate it.
func (s *Source) Prelude() *recordfile.ParsedPrelude {
	if s == nil {
		return nil
	}
	return s.prelude
}

// Size is the file size in bytes.
func (s *Source) Size() int64 {
	if s == nil {
		return 0
	}
	return s.size
}

// OpenSection opens one section as a reader. The returned length is the number
// of bytes the section can yield; the reader does not cross into the next
// section. The caller must close the reader.
func (s *Source) OpenSection(section Section) (io.ReadCloser, int64, error) {
	if s == nil || s.prelude == nil {
		return nil, 0, errors.New("cassette: source is not open")
	}
	offset, length := sectionBounds(s.prelude, s.size, section)
	file, err := os.Open(s.path)
	if err != nil {
		return nil, 0, fmt.Errorf("open cassette %s: %w", s.path, err)
	}
	return &sectionReadCloser{file: file, reader: io.NewSectionReader(file, offset, length)}, length, nil
}

// ReadSection loads one section into memory. It is for the semantic parsers
// that still consume a byte slice; callers that can encode or stream bytes
// should use OpenSection instead.
func (s *Source) ReadSection(ctx context.Context, section Section) ([]byte, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	reader, length, err := s.OpenSection(section)
	if err != nil {
		return nil, err
	}
	defer reader.Close()

	var out bytes.Buffer
	if length > 0 && length <= int64(int(^uint(0)>>1)) {
		out.Grow(int(length))
	}
	buf := make([]byte, 64<<10)
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		n, readErr := reader.Read(buf)
		if n > 0 {
			out.Write(buf[:n])
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				return out.Bytes(), nil
			}
			return nil, fmt.Errorf("read cassette %s %s: %w", s.path, section, readErr)
		}
	}
}

type sectionReadCloser struct {
	file   *os.File
	reader *io.SectionReader
}

func (r *sectionReadCloser) Read(p []byte) (int, error) {
	return r.reader.Read(p)
}

func (r *sectionReadCloser) Close() error {
	return r.file.Close()
}

// sectionBounds mirrors recordfile.ExtractSections: the request starts at the
// prelude's payload offset, the response follows the request plus the one-byte
// separator, and the response body runs to the end of the file. All offsets are
// clamped to the file size so a truncated recording yields an empty or short
// section rather than a panic.
func sectionBounds(prelude *recordfile.ParsedPrelude, size int64, section Section) (int64, int64) {
	if prelude == nil || size < 0 {
		return 0, 0
	}
	layout := prelude.Header.Layout
	clamp := func(value int64) int64 {
		if value < 0 {
			return 0
		}
		if value > size {
			return size
		}
		return value
	}
	reqStart := clamp(prelude.PayloadOffset)
	reqEnd := clamp(prelude.PayloadOffset + layout.ReqHeaderLen + layout.ReqBodyLen)
	if reqEnd < reqStart {
		reqEnd = reqStart
	}
	reqBodyStart := clamp(prelude.PayloadOffset + layout.ReqHeaderLen)
	if reqBodyStart < reqStart {
		reqBodyStart = reqStart
	}
	if reqBodyStart > reqEnd {
		reqBodyStart = reqEnd
	}
	resStart := clamp(reqEnd + 1)
	if resStart < reqEnd {
		resStart = reqEnd
	}
	resBodyStart := clamp(resStart + layout.ResHeaderLen)
	if resBodyStart < resStart {
		resBodyStart = resStart
	}
	if resBodyStart > size {
		resBodyStart = size
	}
	switch section {
	case SectionRequestFull:
		return reqStart, reqEnd - reqStart
	case SectionRequestBody:
		return reqBodyStart, reqEnd - reqBodyStart
	case SectionResponseFull:
		return resStart, size - resStart
	case SectionResponseBody:
		return resBodyStart, size - resBodyStart
	default:
		return 0, 0
	}
}
