package query

import (
	"context"
	"errors"

	auditpkg "github.com/kingfs/Trajecta/internal/audit"
)

// TraceXIR is the Exchange IR audit projection of one cassette, computed on
// demand and never persisted.
type TraceXIR struct {
	ID     string
	Result *auditpkg.Result
}

// InspectTraceXIR returns the audit projection of the trace. An unsupported
// protocol is returned as the audit package's error so the caller can report
// the same message and 422 status; every other read failure keeps the historical
// "trace cassette is unreadable" wording.
func (s *TraceReadService) InspectTraceXIR(ctx context.Context, traceID string) (*TraceXIR, error) {
	entry, absPath, err := s.loadTrace(traceID)
	if err != nil {
		return nil, err
	}
	inspector := auditpkg.New()
	inspector.Detectors = s.detectors
	inspector.Suppressed = s.suppressed
	result, err := inspector.InspectFile(ctx, absPath)
	if err != nil {
		if errors.Is(err, auditpkg.ErrUnsupportedProtocol) {
			return nil, err
		}
		return nil, ErrTraceXIRUnreadable
	}
	return &TraceXIR{ID: entry.ID, Result: result}, nil
}
