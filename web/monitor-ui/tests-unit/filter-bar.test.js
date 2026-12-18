import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { describe, it } from "node:test";

import { filterChipCount, filterToggleText, removeFilterChip } from "../src/components/patterns/filter-bar-model.ts";

describe("FilterBar chips", () => {
  const chips = [
    { key: "model:gpt-5" },
    { key: "status:failed" },
    { key: "harness:codex" },
  ];

  it("counts the applied chips", () => {
    assert.equal(filterChipCount(chips), 3);
    assert.equal(filterChipCount([]), 0);
  });

  it("removes only the chip that was asked for", () => {
    const remaining = removeFilterChip(chips, "status:failed");
    assert.deepEqual(
      remaining.map((chip) => chip.key),
      ["model:gpt-5", "harness:codex"],
    );
  });

  it("labels the collapsed toggle with the count", () => {
    assert.equal(filterToggleText("Filters", 2), "Filters (2)");
  });
});

describe("FilterBar collapse contract", () => {
  const source = readFileSync(new URL("../src/components/patterns/filter-bar.tsx", import.meta.url), "utf8");

  it("defaults to the legacy single-row behaviour", () => {
    assert.match(source, /collapsible = false/);
    assert.match(source, /if \(!collapsible\)/);
  });

  it("folds the fields behind a toggle below 900px only when enabled", () => {
    assert.match(source, /aria-expanded=\{expanded\}/);
    assert.match(source, /max-\[900px\]:hidden/);
    assert.match(source, /min-\[901px\]:hidden/);
    assert.doesNotMatch(source, /max-md:/);
  });

  it("shows the count on the toggle", () => {
    assert.match(source, /common\.filtersCount/);
    assert.match(source, /activeCount/);
  });
});
