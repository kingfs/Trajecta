import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { describe, it } from "node:test";

import { MAX_STAT_COLUMNS, normalizeStatColumns, statCellClass } from "../src/components/patterns/stat-strip-model.ts";

describe("StatStrip columns", () => {
  it("caps eight columns at six and warns", () => {
    const warnings = [];
    const effective = normalizeStatColumns(8, (message) => warnings.push(message));
    assert.equal(MAX_STAT_COLUMNS, 6);
    assert.equal(effective, 6);
    assert.equal(warnings.length, 1);
    assert.match(warnings[0], /at most 6/);
  });

  it("keeps the supported counts", () => {
    assert.equal(normalizeStatColumns(4, () => {}), 4);
    assert.equal(normalizeStatColumns(5, () => {}), 5);
    assert.equal(normalizeStatColumns(6, () => {}), 6);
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
    assert.match(source, /\{spark \?/);
    assert.match(source, /title=\{typeof label === "string"/);
  });

  it("MetricTile forwards to Stat instead of drawing its own tile", () => {
    const source = readFileSync(new URL("../src/components/ui/metric-tile.tsx", import.meta.url), "utf8");
    assert.match(source, /<Stat/);
    assert.doesNotMatch(source, /<article/);
  });
});
