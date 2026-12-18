import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { describe, it } from "node:test";

const read = (path) => readFileSync(new URL(path, import.meta.url), "utf8");

/*
 * The old monitor lists keep their contract: only the proportion bar from
 * entities/breakdown is wired in, and the virtual-row hook stays standalone
 * until RequestList can flatten its failure groups and nested rows without
 * losing the sticky column head.
 */
describe("BreakdownList ratio-bar integration", () => {
  const source = read("../src/components/monitor/BreakdownList.tsx");

  it("uses the shared breakdown model for the bar scale", () => {
    assert.match(source, /from "\.\.\/\.\.\/entities\/breakdown\/breakdownModel"/);
    assert.match(source, /breakdownMax\(/);
    assert.match(source, /breakdownShare\(item\.count, max\)/);
  });

  it("keeps the legacy link, formatter, count and test hooks", () => {
    assert.match(source, /linkFor/);
    assert.match(source, /formatter\(item\)/);
    assert.match(source, /item\.count/);
    for (const token of ["breakdown-card", "breakdown-title", "breakdown-list", "breakdown-row", "breakdown-label"]) {
      assert.ok(source.includes(token), `BreakdownList must keep the ${token} hook`);
    }
  });
});

describe("useVirtualRows", () => {
  const source = read("../src/hooks/useVirtualRows.ts");

  it("is opt-in above the documented threshold", () => {
    assert.match(source, /export const VIRTUAL_ROW_THRESHOLD = 200/);
    assert.match(source, /useVirtualizer\(/);
    assert.match(source, /enabled/);
  });

  it("documents the deferred RequestList integration point", () => {
    assert.match(source, /RequestList/);
    assert.match(source, /buildRequestRows/);
  });

  it("does not fetch or read URL state", () => {
    assert.doesNotMatch(source, /fetch\(|useJSON|useSearchParams/);
  });
});
