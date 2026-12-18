import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { describe, it } from "node:test";

import { MAX_STAT_COLUMNS, normalizeStatColumns, statCellClass } from "../src/components/patterns/stat-strip-model.ts";

describe("StatStrip columns", () => {
  it("keeps the legacy eight-column layout", () => {
    const warnings = [];
    assert.equal(MAX_STAT_COLUMNS, 8);
    assert.equal(normalizeStatColumns(8, (message) => warnings.push(message)), 8);
    assert.equal(warnings.length, 0);
  });

  it("caps a larger requested count and warns", () => {
    const warnings = [];
    const effective = normalizeStatColumns(9, (message) => warnings.push(message));
    assert.equal(effective, 8);
    assert.equal(warnings.length, 1);
    assert.match(warnings[0], /at most 8/);
  });

  it("keeps the supported counts", () => {
    for (const count of [4, 5, 6, 8]) {
      assert.equal(normalizeStatColumns(count, () => {}), count);
    }
  });
});

describe("Stat capabilities", () => {
  it("emphasis carries the brand tint", () => {
    assert.match(statCellClass(true), /border-brand-border/);
    assert.match(statCellClass(true), /bg-brand-soft/);
    assert.doesNotMatch(statCellClass(false), /bg-brand-soft/);
  });

  it("Stat renders the spark slot and the component keeps the label title", () => {
    const source = readFileSync(new URL("../src/components/patterns/stat-strip.tsx", import.meta.url), "utf8");
    assert.match(source, /spark\?: React\.ReactNode/);
    assert.match(source, /emphasis\?: boolean/);
    assert.match(source, /\{spark \?/);
    assert.match(source, /title=\{typeof label === "string"/);
  });

  it("uses the legacy 900px breakpoint instead of changing the global md one", () => {
    const source = readFileSync(new URL("../src/components/patterns/stat-strip.tsx", import.meta.url), "utf8");
    assert.match(source, /max-\[900px\]/);
    assert.doesNotMatch(source, /max-md:/);
  });
});
