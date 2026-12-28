package contentguard

import (
	"context"

	"github.com/kingfs/Trajecta/pkg/detect"
)

// Scanner adapts one contentguard family to pkg/detect.Scanner. It is the
// bridge a future audit-lane plugin can register without reimplementing the
// matching logic; the current product registers observation plugins (see
// internal/detector/builtin_contentguard.go) and tests this adapter directly.
//
// Like every detect.Scanner it never mutates or retains in.Raw. When in.Spans
// is non-empty the whole buffer is still scanned once so context and boundary
// checks stay identical to a whole-buffer scan; pkg/detect.Engine then keeps
// only matches contained in the declared spans.
type Scanner struct {
	name     string
	family   Family
	detector *Detector
}

// NewScanner builds a detect.Scanner for one family.
func NewScanner(name string, family Family, opts Options) *Scanner {
	return &Scanner{name: name, family: family, detector: New(opts)}
}

// Name implements detect.Scanner.
func (s *Scanner) Name() string {
	if s == nil || s.name == "" {
		return "contentguard"
	}
	return s.name
}

// Scan implements detect.Scanner.
func (s *Scanner) Scan(ctx context.Context, in detect.Input) ([]detect.Match, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	if s == nil || s.detector == nil || len(in.Raw) == 0 {
		return nil, nil
	}
	matches := s.detector.ScanFamily(s.family, in.Raw)
	if len(matches) == 0 {
		return nil, nil
	}
	out := make([]detect.Match, 0, len(matches))
	for _, m := range matches {
		meta := make(map[string]string, len(m.Metadata)+3)
		meta["report_only"] = "true"
		meta["maskable"] = "false"
		if rule, ok := RuleByName(m.Rule); ok {
			meta["kind"] = rule.Kind
		}
		for k, v := range m.Metadata {
			meta[k] = v
		}
		out = append(out, detect.Match{
			Span:       detect.Span{Start: m.Start, End: m.End, Path: in.Meta["path"], Kind: in.Meta["point"]},
			Rule:       m.Rule,
			Confidence: m.Confidence,
			Value:      string(m.Value(in.Raw)),
			Metadata:   meta,
		})
	}
	return out, nil
}

var _ detect.Scanner = (*Scanner)(nil)
