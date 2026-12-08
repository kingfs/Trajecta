package gateway

import (
	"fmt"
	"strings"

	"github.com/kingfs/Trajecta/pkg/protocolconvert"
	"github.com/kingfs/Trajecta/pkg/recordfile"
	"github.com/kingfs/Trajecta/pkg/secretmask"
	"github.com/kingfs/Trajecta/pkg/xir"
)

// Converter is the request-side conversion a target may need. The proxy's
// protocolConversion implements it; the gateway only sees the stable methods.
type Converter interface {
	ConvertRequest([]byte) ([]byte, []protocolconvert.Warning, error)
	UpstreamPath() (string, error)
}

// Masker is the request-side stand-in renderer. *secretmask.Vault implements
// it. The interface exists so the transform can be tested without a Vault.
type Masker interface {
	Mask([]byte) ([]byte, []secretmask.MaskEvent)
}

// ProtocolMasker is an optional Masker extension that receives the wire protocol
// so it can apply protocol-aware (XIR field-scoped) detection. A Masker that does
// not implement it is called with Mask alone; the detection-plugin coordinator
// implements it to scope detection to the IR fields each plugin declares.
type ProtocolMasker interface {
	MaskWithProtocol(body []byte, protocol string) ([]byte, []secretmask.MaskEvent)
}

// ProtocolConverter is an optional Converter extension that names the wire
// protocol of the body it produced. Masking must parse the converted body with
// the target codec, not the client's: after a chat -> messages conversion the
// bytes are messages-shaped, and parsing them as chat would either fail (and
// silently fall back to the byte path) or, worse, read a sealed marker out of a
// field that only exists in the other protocol.
type ProtocolConverter interface {
	Converter
	UpstreamProtocol() string
}

// ConverterFactory builds a converter from the post-alias record body. It is
// called only after the alias rewrite, because conversion protocol selection
// depends on the wire model. Returning nil means native passthrough.
type ConverterFactory func(recordBody []byte) (Converter, error)

// RequestTransform is the fixed request-side order:
//
//	alias rewrite -> record body -> conversion -> masking -> wire body
//
// The record body is what the cassette records (post-alias, pre-conversion and
// pre-mask). The wire body is what the upstream receives.
type RequestTransform struct {
	RequestedModel string
	UpstreamModel  string
	// ClientPath is the entrypoint path the client called, before any path
	// rewrite. It is the "from" side of the protocol ledger.
	ClientPath   string
	ConverterFor ConverterFactory
	Masker       Masker
	// Protocol is the wire protocol used for detection-plugin masking
	// (chat_completions/responses/messages/gemini). When set and the Masker
	// implements ProtocolMasker, masking is scoped to the XIR fields the
	// detection plugins declare.
	Protocol string
}

// RequestResult is the outcome of one request transform.
type RequestResult struct {
	// Body keeps the client and final wire bytes as one explicit pair.
	Body *Body
	// RecordBody is the alias-rewritten body the recorder must keep.
	RecordBody []byte
	// WireBody is the body to send upstream (converted and/or masked).
	WireBody []byte
	// Converter is nil for a native passthrough or when no factory was set.
	Converter Converter
	// PathOverride is the upstream path a converter requires (Gemini model in
	// the path). Empty means keep the client path.
	PathOverride string
	// Warnings are the conversion's loss ledger entries.
	Warnings []protocolconvert.Warning
	// MaskEvents are the stand-ins rendered on the wire body.
	MaskEvents []secretmask.MaskEvent

	// RequestedModel, UpstreamModel and ClientPath are the identity the ledger
	// reports; they are copied from the transform so the result can render its
	// own evidence without the caller re-deriving it.
	RequestedModel string
	UpstreamModel  string
	ClientPath     string

	AliasApplied      bool
	ConversionApplied bool
	Masked            bool
}

// Apply runs the request transform. Alias-rewrite failures are non-fatal and
// fall back to the original bytes (the routing layer already decided the
// model); converter lookup and conversion failures are returned to the caller
// for the proxy's 4xx/failover classification. Masking never fails.
func (t RequestTransform) Apply(client []byte) (RequestResult, error) {
	body := NewBody(client)
	result := RequestResult{
		Body:           body,
		RecordBody:     client,
		WireBody:       client,
		RequestedModel: t.RequestedModel,
		UpstreamModel:  t.UpstreamModel,
		ClientPath:     t.ClientPath,
	}
	record := client
	if upstream := strings.TrimSpace(t.UpstreamModel); upstream != "" &&
		!strings.EqualFold(upstream, strings.TrimSpace(t.RequestedModel)) {
		if rewritten, ok, err := xir.RewriteModel(client, upstream); err == nil && ok {
			record = rewritten
			result.AliasApplied = true
		}
	}
	body.SetWire(record)
	result.RecordBody = body.WireBytes()
	result.WireBody = body.WireBytes()

	wireBody := record

	if t.ConverterFor != nil {
		converter, err := t.ConverterFor(wireBody)
		if err != nil {
			return result, err
		}
		if converter != nil {
			converted, warnings, err := converter.ConvertRequest(wireBody)
			if err != nil {
				return result, err
			}
			result.Converter = converter
			result.Warnings = warnings
			body.SetWire(converted)
			result.WireBody = body.WireBytes()
			result.ConversionApplied = true
			path, err := converter.UpstreamPath()
			if err != nil {
				return result, err
			}
			result.PathOverride = path
		}
	}

	if t.Masker != nil {
		var masked []byte
		var events []secretmask.MaskEvent
		maskProtocol := t.Protocol
		if converted, ok := result.Converter.(ProtocolConverter); ok {
			if upstream := strings.TrimSpace(converted.UpstreamProtocol()); upstream != "" {
				maskProtocol = upstream
			}
		}
		if pm, ok := t.Masker.(ProtocolMasker); ok && maskProtocol != "" {
			masked, events = pm.MaskWithProtocol(result.WireBody, maskProtocol)
		} else {
			masked, events = t.Masker.Mask(result.WireBody)
		}
		if len(events) > 0 {
			if masked == nil {
				return result, fmt.Errorf("gateway: masker returned nil body with %d events", len(events))
			}
			body.SetWire(masked)
			result.WireBody = body.WireBytes()
			result.MaskEvents = events
			result.Masked = true
		}
	}
	return result, nil
}

// Ledger renders what this transform changed as the cassette's transform
// ledger. clientBytes is the length of the body the client actually sent,
// before the proxy injected stream_options; streamOptionsInjected reports
// whether it did.
//
// The wire body itself never appears here: the cassette records the client
// exchange by design, so the ledger may only carry rule names, lengths and a
// digest. A transform that did not happen is left nil and omitted from the JSON
// rather than rendered as an empty object.
func (r RequestResult) Ledger(clientBytes int, streamOptionsInjected bool) recordfile.TransformLedger {
	ledger := recordfile.TransformLedger{
		StreamOptionsInjected: streamOptionsInjected,
		ClientBytes:           clientBytes,
		WireBytes:             len(r.WireBody),
		WireSHA256:            recordfile.SHA256Hex(r.WireBody),
	}
	if r.AliasApplied {
		ledger.Alias = &recordfile.TransformAlias{From: r.RequestedModel, To: r.UpstreamModel}
	}
	if r.ConversionApplied {
		to := ""
		if converted, ok := r.Converter.(ProtocolConverter); ok {
			to = converted.UpstreamProtocol()
		}
		ledger.Protocol = &recordfile.TransformProtocol{From: r.ClientPath, To: to}
	}
	if r.Masked {
		ledger.Mask = MaskLedger(r.MaskEvents)
	}
	return ledger
}

// MaskLedger renders a mask-event list as the ledger's mask entry: the count
// and the distinct rule names, never the matched values.
func MaskLedger(events []secretmask.MaskEvent) *recordfile.TransformMask {
	if len(events) == 0 {
		return nil
	}
	rules := make([]string, 0, len(events))
	seen := make(map[string]struct{}, len(events))
	for _, event := range events {
		name := event.RuleName()
		if name == "" {
			continue
		}
		if _, ok := seen[name]; ok {
			continue
		}
		seen[name] = struct{}{}
		rules = append(rules, name)
	}
	return &recordfile.TransformMask{Count: len(events), Rules: rules}
}
