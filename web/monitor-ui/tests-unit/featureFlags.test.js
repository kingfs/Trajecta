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
  it("keeps every route on legacy until the default flip lands", () => {
    // The flip is intentionally deferred (D84): legacy pages and their e2e
    // coverage are still shipped for one release. When 2.24 deletes them, the
    // ROUTE_UI_DEFAULTS entries flip together with the spec migration.
    for (const path of ["/traces/t-1", "/sessions/s-1", "/overview", "/quality", "/system", "/models/gpt-5", "/channels/c-1", "/routing"]) {
      assert.equal(defaultUiVariant(path), "legacy", path);
    }
  });
});
