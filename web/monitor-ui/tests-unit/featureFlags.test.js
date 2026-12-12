import assert from "node:assert/strict";
import { describe, it } from "node:test";

import { pickUi, uiVariantFrom, UI_VARIANT_PARAM } from "../src/app/featureFlags.ts";

describe("ui variant resolution", () => {
  it("prefers the URL over storage", () => {
    assert.equal(uiVariantFrom("?ui=next", "legacy"), "next");
    assert.equal(uiVariantFrom("?ui=legacy", "next"), "legacy");
  });

  it("falls back to storage", () => {
    assert.equal(uiVariantFrom("", "next"), "next");
    assert.equal(uiVariantFrom("?ui=unknown", "next"), "next");
  });

  it("defaults to legacy", () => {
    assert.equal(uiVariantFrom("", null), "legacy");
    assert.equal(uiVariantFrom("?other=1", "nonsense"), "legacy");
  });

  it("keeps the parameter name stable", () => {
    assert.equal(UI_VARIANT_PARAM, "ui");
  });

  it("picks the element without branching at the call site", () => {
    assert.equal(pickUi("legacy", "old", "new"), "old");
    assert.equal(pickUi("next", "old", "new"), "new");
  });
});
