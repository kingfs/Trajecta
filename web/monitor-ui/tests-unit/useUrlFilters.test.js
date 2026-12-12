import assert from "node:assert/strict";
import { describe, it } from "node:test";

import { countActiveFilters, filterDefaults, isFilterActive } from "../src/lib/url/filter-schema.ts";

const schema = {
  q: { type: "string", default: "" },
  model: { type: "string", default: "" },
  page: { type: "number", default: 1 },
  status: { type: "enum", values: ["", "success", "failed"], default: "" },
  harness: { type: "string[]", default: [] },
};

describe("useUrlFilters schema helpers", () => {
  it("exposes the parser defaults", () => {
    assert.deepEqual(filterDefaults(schema), { q: "", model: "", page: 1, status: "", harness: [] });
  });

  it("counts only values that differ from the default", () => {
    assert.equal(countActiveFilters(schema, { q: "", model: "", page: 1, status: "", harness: [] }), 0);
    assert.equal(countActiveFilters(schema, { q: "error", model: "", page: 1, status: "failed", harness: [] }), 2);
    assert.equal(countActiveFilters(schema, { q: "", model: "gpt-5", page: 3, status: "", harness: ["codex"] }), 3);
  });

  it("treats a non-empty array as active", () => {
    assert.equal(isFilterActive(schema.harness, ["codex"]), true);
    assert.equal(isFilterActive(schema.harness, []), false);
  });

  it("number and enum defaults are not active", () => {
    assert.equal(isFilterActive(schema.page, 1), false);
    assert.equal(isFilterActive(schema.page, 2), true);
    assert.equal(isFilterActive(schema.status, "success"), true);
  });
});
