import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { describe, it } from "node:test";

import {
  filterOptions,
  mergeSelectedOptions,
  sameSelection,
  selectionSummary,
  toggleOption,
} from "../src/components/patterns/multi-select-model.ts";

const source = readFileSync(new URL("../src/components/patterns/multi-select.tsx", import.meta.url), "utf8");

const options = [
  { value: "openai", label: "OpenAI", count: 12 },
  { value: "anthropic", label: "Anthropic", count: 4 },
  { value: "deepseek", label: "DeepSeek", count: 1 },
];

describe("MultiSelect model", () => {
  it("keeps option order and adds selected values missing from the options", () => {
    const merged = mergeSelectedOptions(options, ["gone", "openai"]);
    assert.deepEqual(
      merged.map((option) => [option.value, option.label]),
      [
        ["gone", "gone"],
        ["openai", "OpenAI"],
        ["anthropic", "Anthropic"],
        ["deepseek", "DeepSeek"],
      ],
    );
  });

  it("does not duplicate options or selected fallbacks", () => {
    const merged = mergeSelectedOptions(options, ["gone", "gone", "openai"]);
    assert.equal(merged.filter((option) => option.value === "gone").length, 1);
    assert.equal(merged.filter((option) => option.value === "openai").length, 1);
  });

  it("returns the options when nothing is selected", () => {
    assert.deepEqual(mergeSelectedOptions(options, []), options);
  });

  it("toggles a value on and off without mutating the input", () => {
    const selected = ["openai"];
    const added = toggleOption(selected, "anthropic");
    assert.deepEqual(added, ["openai", "anthropic"]);
    assert.deepEqual(selected, ["openai"]);

    const removed = toggleOption(added, "openai");
    assert.deepEqual(removed, ["anthropic"]);
    assert.deepEqual(added, ["openai", "anthropic"]);
  });

  it("compares selections by content for the optimistic-toggle ref sync", () => {
    assert.equal(sameSelection(["a", "b"], ["a", "b"]), true);
    assert.equal(sameSelection(["a", "b"], ["b", "a"]), false);
    assert.equal(sameSelection([], []), true);
    assert.equal(sameSelection(["a"], ["a", "b"]), false);
  });

  it("filters by label or value, case-insensitively and trimmed", () => {
    assert.deepEqual(
      filterOptions(options, "  OPEn ").map((option) => option.value),
      ["openai"],
    );
    assert.deepEqual(
      filterOptions(options, "deep").map((option) => option.value),
      ["deepseek"],
    );
    assert.deepEqual(filterOptions(options, "   "), options);
    assert.deepEqual(filterOptions(options, "nope"), []);
  });

  it("summarises no selection, one selection and multiple selections", () => {
    assert.deepEqual(selectionSummary([], options), { kind: "none", count: 0, label: null });
    assert.deepEqual(selectionSummary(["anthropic"], options), {
      kind: "single",
      count: 1,
      label: "Anthropic",
    });
    assert.deepEqual(selectionSummary(["missing"], options), { kind: "single", count: 1, label: "missing" });
    assert.deepEqual(selectionSummary(["openai", "anthropic"], options), {
      kind: "multiple",
      count: 2,
      label: null,
    });
  });

  it("counts unique selected values", () => {
    assert.deepEqual(selectionSummary(["openai", "openai"], options), {
      kind: "single",
      count: 1,
      label: "OpenAI",
    });
    assert.equal(selectionSummary(["openai", "anthropic", "openai"], options).count, 2);
  });
});

describe("MultiSelect markup contract", () => {
  it("uses the Radix popover and checkbox primitives", () => {
    assert.match(source, /from "@\/components\/ui\/popover"/);
    assert.match(source, /from "@\/components\/ui\/checkbox"/);
    assert.match(source, /<Popover\b/);
    assert.match(source, /<PopoverContent\b/);
    assert.match(source, /<Checkbox\b/);
    assert.doesNotMatch(source, /<fieldset/);
  });

  it("routes every user-visible string through the locale", () => {
    for (const key of [
      "common.selectedCount",
      "common.searchOptions",
      "common.clearSelection",
      "common.loadingOptions",
      "common.noOptions",
      "common.noOptionsDetail",
      "common.optionsLoadError",
    ]) {
      assert.match(source, new RegExp(`${key.replace(".", "\\.")}`), `${key} key missing`);
    }
  });

  it("keeps the popover open on option toggle and wires checkboxes by label", () => {
    assert.match(source, /onCheckedChange=\{\(\) => emitToggle\(option\.value\)\}/);
    assert.match(source, /const emitToggle = \(value: string\) => \{\s*const next = toggleOption\(selectedRef\.current, value\);/);
    assert.match(source, /selectedRef\.current = next;/);
    assert.match(source, /aria-label=\{option\.label \|\| option\.value\}/);
    assert.doesNotMatch(source, /PopoverClose/);
  });

  it("focuses the search field when opened and leaves closing focus to Radix", () => {
    assert.match(source, /onOpenAutoFocus=/);
    assert.match(source, /searchRef\.current\?\.focus\(\)/);
    assert.match(source, /type="search"/);
    assert.match(source, /placeholder=\{t\("common\.searchOptions"\)\}/);
  });

  it("separates the label and summary with an explicit space for a stable accessible name", () => {
    // The trigger is a flex row; without a literal space the accessible name
    // collapses to "Channel2 selected" whenever the layout gap is not part of
    // the accessibility tree.
    assert.match(source, /\{label\}<\/span>\s*\{summaryText === null \? null : \(/);
    assert.match(source, /\{" "\}/);
    assert.match(
      source,
      /summary\.kind === "single" \? summary\.label : summary\.kind === "multiple" \? t\("common\.selectedCount", \{ count: summary\.count \}\) : null/,
    );
  });

  it("fills the trigger so the chevron sits at the right padding edge", () => {
    assert.match(source, /items-center justify-between gap-2 rounded-md border border-border bg-secondary px-3/);
    assert.match(source, /<span className="flex min-w-0 flex-1 items-center gap-1\.5">/);
    assert.match(source, /<ChevronDown className=\{cn\("size-3\.5 shrink-0/);
  });

  it("shows the selected fallbacks and the clear button", () => {
    assert.match(source, /mergeSelectedOptions\(options, selected\)/);
    assert.match(source, /onClick=\{emitClear\}/);
    assert.match(source, /const emitClear = \(\) => \{\s*selectedRef\.current = \[\];\s*onChange\(\[\]\);/);
    assert.match(source, /disabled=\{disabled \|\| summary\.count === 0\}/);
  });

  it("exposes stable data-slot hooks for integration tests", () => {
    assert.match(source, /data-slot="multi-select-trigger"/);
    assert.match(source, /data-slot="multi-select-content"/);
    assert.match(source, /data-slot="multi-select-search"/);
    assert.match(source, /data-slot="multi-select-options"/);
  });
});
