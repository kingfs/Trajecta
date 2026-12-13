import assert from "node:assert/strict";
import { describe, it } from "node:test";

import { defaultUiVariant, pickUi, uiVariantFrom, UI_VARIANT_PARAM } from "../src/app/featureFlags.ts";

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

describe("route defaults", () => {
  it("serves the rewritten page on every flipped route", () => {
    // The cutover flag was flipped with the spec migration: the new information
    // architecture is the default, and `?ui=legacy` is the only way back until
    // the legacy pages are deleted.
    for (const path of ["/traces/t-1", "/sessions/s-1", "/overview", "/quality", "/system", "/models/gpt-5", "/channels/c-1", "/routing"]) {
      assert.equal(defaultUiVariant(path), "next", path);
    }
  });

  it("falls back to legacy for a route that has no rewrite yet", () => {
    assert.equal(defaultUiVariant("/events"), "legacy");
    assert.equal(defaultUiVariant("/connect"), "legacy");
  });
});
