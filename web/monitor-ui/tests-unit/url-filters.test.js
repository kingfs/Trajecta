import assert from "node:assert/strict";
import { describe, it } from "node:test";

import { countActiveFilters, filterDefault, filterDefaults, isFilterActive } from "../src/lib/url/filter-schema.ts";

const schema = {
  q: { type: "string", default: "" },
  model: { type: "string", default: "" },
  page: { type: "number", default: 1 },
  status: { type: "enum", values: ["", "success", "failed"], default: "" },
  harness: { type: "string[]", default: [] },
};

describe("url filter defaults", () => {
  it("exposes one default per key", () => {
    assert.deepEqual(filterDefaults(schema), { q: "", model: "", page: 1, status: "", harness: [] });
  });

  it("returns the schema default of a single key", () => {
    assert.equal(filterDefault(schema.page), 1);
    assert.deepEqual(filterDefault(schema.harness), []);
  });

  it("treats the default value as inactive", () => {
    assert.equal(isFilterActive(schema.q, ""), false);
    assert.equal(isFilterActive(schema.page, 1), false);
  });

  it("treats a different scalar as active", () => {
    assert.equal(isFilterActive(schema.q, "timeout"), true);
    assert.equal(isFilterActive(schema.page, 2), true);
  });

  it("treats a non-empty array as active", () => {
    assert.equal(isFilterActive(schema.harness, ["codex"]), true);
    assert.equal(isFilterActive(schema.harness, []), false);
  });

  it("treats any enum member other than the default as active", () => {
    assert.equal(isFilterActive(schema.status, "failed"), true);
    assert.equal(isFilterActive(schema.status, "success"), true);
  });

  it("counts nothing for a default page", () => {
    assert.equal(countActiveFilters(schema, { q: "", model: "", page: 1, status: "", harness: [] }), 0);
  });

  it("counts each active filter once", () => {
    assert.equal(countActiveFilters(schema, { q: "x", page: 1, status: "", harness: ["a", "b"] }), 2);
  });

  it("clearAll is represented by the defaults", () => {
    const cleared = filterDefaults(schema);
    assert.equal(countActiveFilters(schema, cleared), 0);
  });

  it("an undefined value is inactive, not an empty string match", () => {
    assert.equal(isFilterActive(schema.model, undefined), false);
    assert.equal(isFilterActive(schema.harness, undefined), false);
  });
});
