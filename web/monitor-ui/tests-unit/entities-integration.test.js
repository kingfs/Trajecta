import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { describe, it } from "node:test";

const read = (path) => readFileSync(new URL(path, import.meta.url), "utf8");

/*
 * BreakdownList keeps using only the proportion-bar model from
 * entities/breakdown. The traffic tables later reintroduced entities/trace and
 * entities/session with the full legacy fields, failure groups, nested rows and
 * a windowed row hook for pages above its threshold, so the virtual-row blocker
 * described here no longer applies to the row entity itself.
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
