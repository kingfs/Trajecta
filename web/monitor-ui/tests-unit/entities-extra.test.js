import assert from "node:assert/strict";
import { describe, it } from "node:test";

import { BREAKDOWN_COLUMNS, breakdownMax, breakdownShare } from "../src/entities/breakdown/breakdownModel.ts";

describe("breakdownModel", () => {
  it("scales bars against the largest row", () => {
    assert.equal(breakdownShare(50, 100), 0.5);
    assert.equal(breakdownShare(0, 100), 0);
    assert.equal(breakdownShare(10, 0), 0);
    assert.equal(breakdownMax([{ key: "a", label: "a", value: 10 }, { key: "b", label: "b", value: 30 }]), 30);
  });

  it("declares the shared column contract", () => {
    assert.deepEqual([...BREAKDOWN_COLUMNS], ["label", "value", "share"]);
  });
});
