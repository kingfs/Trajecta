package proxy

import (
	"strings"

	llmspecs "github.com/kingfs/go-llm-specs"
)

// aggregatedModelCreatedAt is the `created` value reported for every synthesized model object.
//
// The OpenAI model schema requires id, object, created and owned_by, and the typed clients built
// from that schema reject an object whose `created` is missing, so the field cannot be left out
// just because this endpoint is answered locally. Trajecta does not track a per-model creation
// time: an entry exists because a channel declares or discovers the model, which has no upstream
// release date to report. A fixed timestamp keeps the payload stable for a given configuration,
// which a per-process clock would not.
const aggregatedModelCreatedAt = 1735689600 // 2025-01-01T00:00:00Z

// modelMetadataKnown reports whether the model registry has metadata for this exact model name.
// It is the same lookup newAggregatedModelListEntry enriches an entry from, so it lives beside it:
// the detail view treats a model as known when it can route it or when this returns true.
func modelMetadataKnown(model string) bool {
	_, ok := llmspecs.Get(model)
	return ok
}

func newAggregatedModelListEntry(model string) aggregatedModelListEntry {
	entry := aggregatedModelListEntry{
		ID:      model,
		Object:  "model",
		Created: aggregatedModelCreatedAt,
		OwnedBy: "trajecta",
	}

	spec, ok := llmspecs.Get(model)
	if !ok {
		return entry
	}

	contextLength := spec.ContextLength()
	maxOutput := spec.MaxOutput()
	entry.CanonicalSlug = spec.ID()
	entry.Name = spec.Name()
	entry.Provider = spec.Provider()
	entry.Description = spec.Description()
	entry.Summary = spec.Summary()
	entry.Family = spec.Family()
	entry.Series = spec.Series()
	entry.Tags = spec.Tags()
	entry.ContextLength = contextLength
	entry.ContextWindow = contextLength
	entry.MaxModelLen = contextLength
	entry.MaxOutput = maxOutput
	entry.MaxOutputTokens = maxOutput
	entry.Architecture = modelArchitecture(spec.Features())
	if entry.Architecture != nil {
		entry.InputModalities = entry.Architecture.InputModalities
		entry.OutputModalities = entry.Architecture.OutputModalities
	}
	entry.TopProvider = &aggregatedModelTopProvider{
		ContextLength:       positiveIntPtr(contextLength),
		MaxCompletionTokens: positiveIntPtr(maxOutput),
	}
	return entry
}

func modelArchitecture(features llmspecs.Capability) *aggregatedModelArchitecture {
	inputs := modalities(features, []capabilityModality{
		{llmspecs.ModalityTextIn, "text"},
		{llmspecs.ModalityImageIn, "image"},
		{llmspecs.ModalityAudioIn, "audio"},
		{llmspecs.ModalityVideoIn, "video"},
		{llmspecs.ModalityFileIn, "file"},
	})
	outputs := modalities(features, []capabilityModality{
		{llmspecs.ModalityTextOut, "text"},
		{llmspecs.ModalityImageOut, "image"},
		{llmspecs.ModalityAudioOut, "audio"},
		{llmspecs.ModalityVideoOut, "video"},
		{llmspecs.ModalityFileOut, "file"},
	})
	if len(inputs) == 0 && len(outputs) == 0 {
		return nil
	}

	return &aggregatedModelArchitecture{
		Modality:         strings.Join(inputs, "+") + "->" + strings.Join(outputs, "+"),
		InputModalities:  inputs,
		OutputModalities: outputs,
	}
}

type capabilityModality struct {
	capability llmspecs.Capability
	name       string
}

func modalities(features llmspecs.Capability, candidates []capabilityModality) []string {
	out := make([]string, 0, len(candidates))
	for _, candidate := range candidates {
		if features.Has(candidate.capability) {
			out = append(out, candidate.name)
		}
	}
	return out
}

func positiveIntPtr(value int) *int {
	if value <= 0 {
		return nil
	}
	return &value
}
