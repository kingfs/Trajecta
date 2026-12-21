import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { describe, it } from "node:test";

const read = (path) => readFileSync(new URL(path, import.meta.url), "utf8");

/*
 * The old monitor lists keep their contract: only the proportion bar from
 * entities/breakdown is wired in. The unused row/table components and the
 * virtual-row hook were removed instead of replacing the legacy lists, which
 * carry more fields, grouping and reveal/locate actions; the hook was also
 * blocked on RequestList's failure groups, nested rows and sticky column head.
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
