import assert from "node:assert/strict";
import { describe, it } from "node:test";

import {
  OBSERVATION_VALUES,
  buildAllSelectOptions,
  buildSelectOptions,
  filterOptionsByDimension,
  observationLabel,
  optionLabel,
  selectedValueLabel,
} from "../src/features/traffic/filterOptions.ts";

/*
 * The traffic filter selects are API-driven: their labels come from the
 * filter-options payload, with the console's own formatting as the fallback.
 * These cases pin each dimension's label rule and the fallback that keeps a
 * deeply-linked or out-of-window value readable and removable.
 */

const TRANSLATIONS = {
  "requests.unparsed": "unparsed",
  "requests.parsed": "parsed",
  "requests.parseFailed": "parse failed",
  "requests.parseQueued": "parse queued",
  "requests.parseRunning": "parse running",
  "requests.parseUnsupported": "unsupported",
};

function translate(key) {
  return TRANSLATIONS[key] ?? key;
}

const OPTIONS = {
  channels: [
    { value: "c-openai", label: "OpenAI primary", count: 12 },
    { value: "c-azure", label: "Azure fallback", count: 3 },
  ],
  models: [{ value: "gpt-5", label: "gpt-5", count: 9 }],
  providers: [
    { value: "openai", label: "openai", count: 10 },
    { value: "openai_compatible", label: "openai_compatible", count: 2 },
  ],
  harnesses: [
    { value: "claude-code", label: "Claude Code 2.0", count: 7 },
    { value: "codex-cli", label: "", count: 1 },
  ],
  observations: [
    { value: "parsed", label: "parsed", count: 8 },
    { value: "failed", label: "failed", count: 2 },
  ],
};

describe("optionLabel", () => {
  it("uses the payload label for channels and models, falling back to the value", () => {
    assert.equal(optionLabel("channel", OPTIONS.channels[0], translate), "OpenAI primary");
    assert.equal(optionLabel("channel", { value: "c-only", label: "" }, translate), "c-only");
    assert.equal(optionLabel("model", OPTIONS.models[0], translate), "gpt-5");
  });

  it("formats providers through formatProviderTag", () => {
    assert.equal(optionLabel("provider", OPTIONS.providers[0], translate), "openai");
    assert.equal(optionLabel("provider", OPTIONS.providers[1], translate), "openai");
  });

  it("prefers the harness label and falls back to a prettified canonical id", () => {
    assert.equal(optionLabel("harness", OPTIONS.harnesses[0], translate), "Claude Code 2.0");
    assert.equal(optionLabel("harness", OPTIONS.harnesses[1], translate), "Codex CLI");
  });

  it("localizes parse statuses", () => {
    assert.equal(optionLabel("observation", { value: "failed", label: "raw-label" }, translate), "parse failed");
    assert.equal(optionLabel("observation", { value: "unknown-state", label: "raw-label" }, translate), "unknown-state");
  });
});

describe("observationLabel", () => {
  it("maps every backend status to its locale key", () => {
    assert.deepEqual([...OBSERVATION_VALUES], ["unparsed", "parsed", "failed", "queued", "running", "unsupported"]);
    assert.equal(observationLabel("unparsed", translate), "unparsed");
    assert.equal(observationLabel("parsed", translate), "parsed");
    assert.equal(observationLabel("failed", translate), "parse failed");
    assert.equal(observationLabel("queued", translate), "parse queued");
    assert.equal(observationLabel("running", translate), "parse running");
    assert.equal(observationLabel("unsupported", translate), "unsupported");
  });

  it("falls back to the raw value when the key is missing or untranslated", () => {
    assert.equal(observationLabel("failed", (key) => key), "failed");
    assert.equal(observationLabel("other", translate), "other");
  });
});

describe("buildSelectOptions", () => {
  it("keeps the value order and carries counts only when the API sent one", () => {
    assert.deepEqual(buildSelectOptions("channel", OPTIONS.channels, translate), [
      { value: "c-openai", label: "OpenAI primary", count: 12 },
      { value: "c-azure", label: "Azure fallback", count: 3 },
    ]);
    assert.deepEqual(buildSelectOptions("model", [{ value: "gpt-5", label: "gpt-5" }], translate), [{ value: "gpt-5", label: "gpt-5" }]);
  });

  it("tolerates a missing payload", () => {
    assert.deepEqual(buildSelectOptions("harness", null, translate), []);
    assert.deepEqual(buildSelectOptions("harness", undefined, translate), []);
  });
});

describe("selectedValueLabel", () => {
  it("uses the option label when the value is present in the window", () => {
    assert.equal(selectedValueLabel("channel", "c-openai", OPTIONS.channels, translate), "OpenAI primary");
    assert.equal(selectedValueLabel("harness", "claude-code", OPTIONS.harnesses, translate), "Claude Code 2.0");
    assert.equal(selectedValueLabel("observation", "failed", OPTIONS.observations, translate), "parse failed");
  });

  it("falls back to a readable form when the value is not in the current window", () => {
    assert.equal(selectedValueLabel("channel", "c-gone", OPTIONS.channels, translate), "c-gone");
    assert.equal(selectedValueLabel("model", "gpt-gone", OPTIONS.models, translate), "gpt-gone");
    assert.equal(selectedValueLabel("provider", "openai_compatible", OPTIONS.providers, translate), "openai");
    assert.equal(selectedValueLabel("harness", "codex-cli", [], translate), "Codex CLI");
    assert.equal(selectedValueLabel("observation", "running", [], translate), "parse running");
  });
});

describe("filterOptionsByDimension / buildAllSelectOptions", () => {
  it("splits the payload into the five dimensions", () => {
    const byDimension = filterOptionsByDimension(OPTIONS);
    assert.equal(byDimension.channel.length, 2);
    assert.equal(byDimension.model.length, 1);
    assert.equal(byDimension.provider.length, 2);
    assert.equal(byDimension.harness.length, 2);
    assert.equal(byDimension.observation.length, 2);
  });

  it("builds all five select option lists and handles a missing payload", () => {
    const all = buildAllSelectOptions(OPTIONS, translate);
    assert.equal(all.channel[0].label, "OpenAI primary");
    assert.equal(all.provider[1].label, "openai");
    assert.equal(all.observation[0].label, "parsed");
    const empty = buildAllSelectOptions(null, translate);
    for (const key of ["channel", "model", "provider", "harness", "observation"]) {
      assert.deepEqual(empty[key], []);
    }
  });
});
