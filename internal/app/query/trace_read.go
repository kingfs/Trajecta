package query

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/kingfs/Trajecta/internal/detector"
	cassette "github.com/kingfs/Trajecta/internal/infra/cassette"
	"github.com/kingfs/Trajecta/internal/router"
	"github.com/kingfs/Trajecta/internal/store"
	"github.com/kingfs/Trajecta/pkg/recordfile"
)

// The trace read path maps the cassette source's errors to the Monitor's
// established answers. The transport turns these sentinels into the matching
// HTTP status and message; the strings are the historical ones.
var (
	// ErrTraceNotFound means the index has no row for the requested id.
	ErrTraceNotFound = errors.New("trace not found")
	// ErrCassetteNotFound means the indexed cassette file is gone.
	ErrCassetteNotFound = errors.New("file not found")
	// ErrCassetteUnreadable means the file exists but is not a usable cassette.
	ErrCassetteUnreadable = errors.New("parse error: trace cassette is unreadable")
	// ErrObservationCassetteNotFound is the observation view's wording for a
	// missing cassette.
	ErrObservationCassetteNotFound = errors.New("trace cassette not found")
	// ErrTraceXIRUnreadable is the XIR view's wording for any read failure that
	// is not an unsupported protocol.
	ErrTraceXIRUnreadable = errors.New("trace cassette is unreadable")
)

// TraceReadOptions wires the read model to the process's store and runtime
// services. ParserEngine is a function so the parser engine selected at route
// registration keeps behaving like the process-wide setting it replaced.
type TraceReadOptions struct {
	Store        *store.Store
	Router       *router.Router
	Suppressed   func(rule string, value []byte) bool
	Detectors    *detector.Runtime
	ParserEngine func() string
}

// TraceReadService assembles the trace detail, raw, observation and XIR views.
type TraceReadService struct {
	store        *store.Store
	router       *router.Router
	suppressed   func(rule string, value []byte) bool
	detectors    *detector.Runtime
	parserEngine func() string
}

// NewTraceReadService builds the trace read model with the given dependencies.
func NewTraceReadService(opts TraceReadOptions) *TraceReadService {
	return &TraceReadService{
		store:        opts.Store,
		router:       opts.Router,
		suppressed:   opts.Suppressed,
		detectors:    opts.Detectors,
		parserEngine: opts.ParserEngine,
	}
}

// LoadTrace opens the index row for one trace. It is the single definition of
// the "trace not found" boundary shared by the route dispatcher and the read
// model.
func LoadTrace(st *store.Store, traceID string) (store.LogEntry, string, error) {
	if st == nil {
		return store.LogEntry{}, "", errors.New("store not configured")
	}
	entry, err := st.GetByID(traceID)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, os.ErrNotExist) || strings.Contains(err.Error(), "no rows") {
			return store.LogEntry{}, "", ErrTraceNotFound
		}
		return store.LogEntry{}, "", err
	}
	absPath, err := filepath.Abs(entry.LogPath)
	if err != nil {
		return store.LogEntry{}, "", err
	}
	return entry, absPath, nil
}

func (s *TraceReadService) loadTrace(traceID string) (store.LogEntry, string, error) {
	if s == nil {
		return store.LogEntry{}, "", errors.New("store not configured")
	}
	return LoadTrace(s.store, traceID)
}

// OpenTraceSource opens a cassette through the unified source reader. Size is
// never a failure condition: only the prelude is read here and the caller asks
// for the sections it needs.
func OpenTraceSource(absPath string) (*cassette.Source, error) {
	source, err := cassette.OpenTrace(absPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, ErrCassetteNotFound
		}
		return nil, ErrCassetteUnreadable
	}
	return source, nil
}

// RawTrace is the streaming raw view: the request and response sections are
// exposed as readers so the transport can encode them chunk by chunk. The
// caller must close it.
type RawTrace struct {
	ID       string
	Prelude  *recordfile.ParsedPrelude
	Request  io.ReadCloser
	Response io.ReadCloser
	Events   []RecordEventView
}

// Close releases both section readers. It is safe to call after a partial open
// and with nil readers.
func (r *RawTrace) Close() {
	if r == nil {
		return
	}
	if r.Request != nil {
		_ = r.Request.Close()
		r.Request = nil
	}
	if r.Response != nil {
		_ = r.Response.Close()
		r.Response = nil
	}
}

// TraceRaw opens the raw request and response sections of one trace. The full
// file is never read: each section is an independent reader over its bounded
// byte range.
func (s *TraceReadService) TraceRaw(ctx context.Context, traceID string) (*RawTrace, error) {
	entry, absPath, err := s.loadTrace(traceID)
	if err != nil {
		return nil, err
	}
	source, err := OpenTraceSource(absPath)
	if err != nil {
		return nil, err
	}
	requestReader, _, err := source.OpenSection(cassette.SectionRequestFull)
	if err != nil {
		return nil, ErrCassetteUnreadable
	}
	responseReader, _, err := source.OpenSection(cassette.SectionResponseFull)
	if err != nil {
		_ = requestReader.Close()
		return nil, ErrCassetteUnreadable
	}
	prelude := source.Prelude()
	events := ToEventViewsFromRecord(timelineEvents(&ParsedData{Header: prelude.Header, Events: prelude.Events}))
	return &RawTrace{
		ID:       entry.ID,
		Prelude:  prelude,
		Request:  requestReader,
		Response: responseReader,
		Events:   events,
	}, nil
}
