package gateway

import (
	"errors"
	"strings"
	"testing"

	"github.com/kingfs/Trajecta/pkg/protocolconvert"
	"github.com/kingfs/Trajecta/pkg/recordfile"
	"github.com/kingfs/Trajecta/pkg/secretmask"
)

type fakeConverter struct {
	in       []byte
	out      []byte
	warnings []protocolconvert.Warning
	path     string
	err      error
}

func (f *fakeConverter) ConvertRequest(body []byte) ([]byte, []protocolconvert.Warning, error) {
	f.in = append([]byte(nil), body...)
	if f.err != nil {
		return nil, nil, f.err
	}
	return f.out, f.warnings, nil
}
func (f *fakeConverter) UpstreamPath() (string, error) { return f.path, nil }

type fakeMasker struct {
	events []secretmask.MaskEvent
	called bool
}

func (f *fakeMasker) Mask(body []byte) ([]byte, []secretmask.MaskEvent) {
	f.called = true
	if len(f.events) == 0 {
		return body, nil
	}
	return []byte(strings.ReplaceAll(string(body), "secret", "xxxxxx")), f.events
}

func TestRequestTransformPassthrough(t *testing.T) {
	client := []byte(`{"model":"m"}`)
	result, err := (RequestTransform{RequestedModel: "m"}).Apply(client)
	if err != nil {
		t.Fatal(err)
	}
	if string(result.RecordBody) != string(client) || string(result.WireBody) != string(client) {
		t.Fatalf("result = %q/%q", result.RecordBody, result.WireBody)
	}
	if result.AliasApplied || result.ConversionApplied || result.Masked {
		t.Fatalf("unexpected flags: %+v", result)
	}
	if result.Body == nil || string(result.Body.Client) != string(client) {
		t.Fatalf("Body = %+v", result.Body)
	}
}

func TestRequestTransformAliasThenConversionThenMask(t *testing.T) {
	converter := &fakeConverter{out: []byte(`CONVERTED`)}
	masker := &fakeMasker{events: []secretmask.MaskEvent{{Start: 0, End: 1}}}
	client := []byte(`{"model":"alias","x":1}`)
	result, err := (RequestTransform{
		RequestedModel: "alias",
		UpstreamModel:  "wire",
		ConverterFor: func(record []byte) (Converter, error) {
			// Alias must already be applied when the converter is built.
			if !strings.Contains(string(record), `"model":"wire"`) {
				t.Fatalf("converter saw pre-alias body: %s", record)
			}
			return converter, nil
		},
		Masker: masker,
	}).Apply(client)
	if err != nil {
		t.Fatal(err)
	}
	if !result.AliasApplied || !result.ConversionApplied || !result.Masked {
		t.Fatalf("flags = %+v", result)
	}
	if !strings.Contains(string(result.RecordBody), `"model":"wire"`) {
		t.Fatalf("record body = %s", result.RecordBody)
	}
	if strings.Contains(string(result.RecordBody), "CONVERTED") {
		t.Fatal("record body was converted")
	}
	if string(result.WireBody) != "CONVERTED" {
		t.Fatalf("wire body = %q", result.WireBody)
	}
	if !masker.called {
		t.Fatal("masker not called")
	}
}

func TestRequestTransformConverterErrorStopsBeforeMask(t *testing.T) {
	want := errors.New("unsupported")
	masker := &fakeMasker{}
	_, err := (RequestTransform{
		RequestedModel: "m",
		ConverterFor:   func([]byte) (Converter, error) { return &fakeConverter{err: want}, nil },
		Masker:         masker,
	}).Apply([]byte(`{"model":"m"}`))
	if !errors.Is(err, want) {
		t.Fatalf("err = %v", err)
	}
	if masker.called {
		t.Fatal("masker called after conversion failure")
	}
}

func TestRequestTransformConverterFactoryError(t *testing.T) {
	want := errors.New("no conversion")
	_, err := (RequestTransform{
		RequestedModel: "m",
		ConverterFor:   func([]byte) (Converter, error) { return nil, want },
	}).Apply([]byte(`{"model":"m"}`))
	if !errors.Is(err, want) {
		t.Fatalf("err = %v", err)
	}
}

func TestRequestTransformNoMaskEventsLeavesBody(t *testing.T) {
	client := []byte(`{"model":"m","secret":1}`)
	result, err := (RequestTransform{RequestedModel: "m", Masker: &fakeMasker{}}).Apply(client)
	if err != nil {
		t.Fatal(err)
	}
	if result.Masked || string(result.WireBody) != string(client) {
		t.Fatalf("result = %+v", result)
	}
}

func TestRequestResultLedgerRecordsPassthroughLengthsOnly(t *testing.T) {
	client := []byte(`{"model":"m","messages":[]}`)
	result, err := (RequestTransform{RequestedModel: "m"}).Apply(client)
	if err != nil {
		t.Fatal(err)
	}
	ledger := result.Ledger(len(client), false)
	if ledger.Alias != nil || ledger.Protocol != nil || ledger.Mask != nil {
		t.Fatalf("passthrough ledger = %+v, want no transform entries", ledger)
	}
	if ledger.StreamOptionsInjected {
		t.Fatal("stream_options_injected = true, want false")
	}
	if ledger.ClientBytes != len(client) || ledger.WireBytes != len(client) {
		t.Fatalf("lengths = %d/%d, want %d/%d", ledger.ClientBytes, ledger.WireBytes, len(client), len(client))
	}
	if ledger.WireSHA256 != recordfile.SHA256Hex(client) {
		t.Fatalf("wire_sha256 = %q, want %q", ledger.WireSHA256, recordfile.SHA256Hex(client))
	}
}

func TestRequestResultLedgerRecordsAliasConversionAndMask(t *testing.T) {
	converter := &fakeConverter{out: []byte(`CONVERTED`)}
	masker := &fakeMasker{events: []secretmask.MaskEvent{
		{Rule: secretmask.RuleOpenAIProject},
		{Rule: secretmask.RuleOpenAIProject},
	}}
	client := []byte(`{"model":"alias","x":1}`)
	result, err := (RequestTransform{
		RequestedModel: "alias",
		UpstreamModel:  "wire",
		ClientPath:     "/v1/messages",
		ConverterFor:   func([]byte) (Converter, error) { return converter, nil },
		Masker:         masker,
	}).Apply(client)
	if err != nil {
		t.Fatal(err)
	}
	ledger := result.Ledger(len(client), true)
	if ledger.Alias == nil || ledger.Alias.From != "alias" || ledger.Alias.To != "wire" {
		t.Fatalf("alias = %+v", ledger.Alias)
	}
	if ledger.Protocol == nil || ledger.Protocol.From != "/v1/messages" {
		t.Fatalf("protocol = %+v", ledger.Protocol)
	}
	if ledger.Mask == nil || ledger.Mask.Count != 2 {
		t.Fatalf("mask = %+v", ledger.Mask)
	}
	if len(ledger.Mask.Rules) != 1 || ledger.Mask.Rules[0] != "openai.project_key" {
		t.Fatalf("mask rules = %v, want the distinct rule names", ledger.Mask.Rules)
	}
	if !ledger.StreamOptionsInjected {
		t.Fatal("stream_options_injected = false, want true")
	}
	if ledger.ClientBytes != len(client) || ledger.WireBytes != len(result.WireBody) {
		t.Fatalf("lengths = %d/%d", ledger.ClientBytes, ledger.WireBytes)
	}
}
