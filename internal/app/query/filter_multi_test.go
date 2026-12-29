package query

import (
	"net/url"
	"reflect"
	"testing"
	"time"
)

func TestParseListFilterMultiValueFacets(t *testing.T) {
	values := url.Values{
		"window":             {"all"},
		"q":                  {"  hello  "},
		"upstream":           {"  upstream-1  "},
		"channel":            {"Chan-A", " chan-b , chan-a "},
		"channels":           {"chan-c,"},
		"model":              {"gpt-4o, GPT-4o, gpt-4o-mini"},
		"models":             {"claude-3"},
		"provider":           {"OpenAI_Compatible, anthropic"},
		"providers":          {"google_genai"},
		"harness":            {"claude-code,codex-cli"},
		"harnesses":          {"codex-cli"},
		"observation":        {"PARSED, failed"},
		"observations":       {"queued, parsed"},
		"observation_status": {"unsupported,not-a-status"},
	}
	filter := ParseListFilter(values, time.UTC)

	checks := []struct {
		name string
		got  any
		want any
	}{
		{"Query", filter.Query, "hello"},
		{"SelectedUpstream", filter.SelectedUpstream, "upstream-1"},
		{"Channels", filter.Channels, []string{"Chan-A", "chan-b", "chan-c"}},
		{"Models", filter.Models, []string{"gpt-4o", "gpt-4o-mini", "claude-3"}},
		{"Providers", filter.Providers, []string{"OpenAI_Compatible", "anthropic", "google_genai"}},
		{"Harnesses", filter.Harnesses, []string{"claude-code", "codex-cli"}},
		{"ObservationStatuses", filter.ObservationStatuses, []string{"parsed", "failed", "queued", "unsupported"}},
		// The HTTP parameters feed the multi-value fields only, so `?model=`
		// is exact rather than falling back to the single field's substring
		// semantics, and no facet is applied twice.
		{"legacy Model empty", filter.Model, ""},
		{"legacy Provider empty", filter.Provider, ""},
		{"legacy Harness empty", filter.Harness, ""},
		{"legacy ObservationStatus empty", filter.ObservationStatus, ""},
	}
	for _, check := range checks {
		if !reflect.DeepEqual(check.got, check.want) {
			t.Errorf("%s = %#v, want %#v", check.name, check.got, check.want)
		}
	}
	if !filter.Since.IsZero() {
		t.Errorf("window=all Since = %v, want zero time", filter.Since)
	}
}

func TestParseListFilterDropsBlankAndInvalidValues(t *testing.T) {
	filter := ParseListFilter(url.Values{
		"channel":            {" , , "},
		"model":              {"   "},
		"provider":           {""},
		"harness":            {",,"},
		"observation":        {"bogus, ,BOGUS"},
		"observations":       {"not-a-status"},
		"observation_status": {"also-invalid"},
	}, time.UTC)
	for name, got := range map[string]int{
		"Channels":            len(filter.Channels),
		"Models":              len(filter.Models),
		"Providers":           len(filter.Providers),
		"Harnesses":           len(filter.Harnesses),
		"ObservationStatuses": len(filter.ObservationStatuses),
	} {
		if got != 0 {
			t.Errorf("%s has %d entries, want none", name, got)
		}
	}
}

func TestParseListFilterRepeatedValuesAccumulate(t *testing.T) {
	filter := ParseListFilter(url.Values{
		"channel":     {"chan-a", "chan-b"},
		"model":       {"gpt-4o", "gpt-4o-mini"},
		"provider":    {"openai_compatible", "anthropic"},
		"harness":     {"claude-code", "codex-cli"},
		"observation": {"parsed", "failed"},
	}, time.UTC)
	if want := []string{"chan-a", "chan-b"}; !reflect.DeepEqual(filter.Channels, want) {
		t.Errorf("Channels = %v, want %v", filter.Channels, want)
	}
	if want := []string{"gpt-4o", "gpt-4o-mini"}; !reflect.DeepEqual(filter.Models, want) {
		t.Errorf("Models = %v, want %v", filter.Models, want)
	}
	if want := []string{"openai_compatible", "anthropic"}; !reflect.DeepEqual(filter.Providers, want) {
		t.Errorf("Providers = %v, want %v", filter.Providers, want)
	}
	if want := []string{"claude-code", "codex-cli"}; !reflect.DeepEqual(filter.Harnesses, want) {
		t.Errorf("Harnesses = %v, want %v", filter.Harnesses, want)
	}
	if want := []string{"parsed", "failed"}; !reflect.DeepEqual(filter.ObservationStatuses, want) {
		t.Errorf("ObservationStatuses = %v, want %v", filter.ObservationStatuses, want)
	}
}

func TestParseSessionListFilterCombinesProjectAndMultiValueFacets(t *testing.T) {
	filter := ParseSessionListFilter(url.Values{
		"project":     {"  /repo/alpha  "},
		"channel":     {"chan-a,chan-b"},
		"model":       {"gpt-4o"},
		"provider":    {"openai_compatible"},
		"harness":     {"claude-code"},
		"observation": {"parsed"},
	}, time.UTC)
	if filter.Project != "/repo/alpha" {
		t.Errorf("Project = %q, want /repo/alpha", filter.Project)
	}
	if want := []string{"chan-a", "chan-b"}; !reflect.DeepEqual(filter.Channels, want) {
		t.Errorf("Channels = %v, want %v", filter.Channels, want)
	}
	if want := []string{"gpt-4o"}; !reflect.DeepEqual(filter.Models, want) {
		t.Errorf("Models = %v, want %v", filter.Models, want)
	}
	if want := []string{"openai_compatible"}; !reflect.DeepEqual(filter.Providers, want) {
		t.Errorf("Providers = %v, want %v", filter.Providers, want)
	}
	if want := []string{"claude-code"}; !reflect.DeepEqual(filter.Harnesses, want) {
		t.Errorf("Harnesses = %v, want %v", filter.Harnesses, want)
	}
	if want := []string{"parsed"}; !reflect.DeepEqual(filter.ObservationStatuses, want) {
		t.Errorf("ObservationStatuses = %v, want %v", filter.ObservationStatuses, want)
	}
}
