/*
 * The plugin marketplace's presentation rules.
 *
 * The page is a grid of vendor cards, and the three facts that make a card
 * recognisable at a glance - the vendor line, the monogram tile and its
 * category tint - are pure functions so they can be pinned here instead of in a
 * browser snapshot. The family switch is a URL filter; its canonicalisation is
 * what keeps the existing `?tab=detection` deep links landing on the right
 * catalog.
 */
import assert from "node:assert/strict";
import { describe, it } from "node:test";

import {
  MONOGRAM_TONES,
  localizedVendor,
  pluginFamilyFromTab,
  pluginMonogram,
  pluginTone,
  filterPlugins,
} from "../src/lib/plugins.js";

describe("localizedVendor", () => {
  it("prefers the active language and falls back to the shared brand spelling", () => {
    const item = { vendor: "Alibaba", vendor_zh: "阿里", vendor_en: "Alibaba Cloud" };
    assert.equal(localizedVendor(item, "zh-CN"), "阿里");
    assert.equal(localizedVendor(item, "en"), "Alibaba Cloud");
    assert.equal(localizedVendor({ vendor: "Zhipu" }, "zh-CN"), "Zhipu");
    assert.equal(localizedVendor({ vendor: "Zhipu" }, "en"), "Zhipu");
    assert.equal(localizedVendor({ vendor_zh: "智谱" }, "en"), "智谱");
    assert.equal(localizedVendor({ vendor_en: "Zhipu AI" }, "zh-CN"), "Zhipu AI");
    assert.equal(localizedVendor(null, "zh-CN"), "");
  });
});

describe("pluginMonogram", () => {
  it("uses the icon slug before the vendor and both before the name", () => {
    assert.equal(pluginMonogram({ icon: "alibaba", vendor: "Alibaba", name: "Aliyun" }), "A");
    assert.equal(pluginMonogram({ icon: "", vendor: "Zhipu", name: "GLM" }), "Z");
    assert.equal(pluginMonogram({ name: "Credential & PII masking", id: "secretmask" }), "C");
    assert.equal(pluginMonogram({ id: "secretmask" }), "S");
  });

  it("keeps a leading non-Latin character and never renders an empty tile", () => {
    assert.equal(pluginMonogram({ name_zh: "阿里百炼" }), "阿");
    assert.equal(pluginMonogram({ name: "Alibaba", name_zh: "阿里百炼" }), "A");
    assert.equal(pluginMonogram({}), "?");
    assert.equal(pluginMonogram(null), "?");
  });
});

describe("pluginTone", () => {
  it("is deterministic per plugin and always a chart-series tone", () => {
    const item = { icon: "alibaba", id: "alibaba" };
    assert.equal(pluginTone(item), pluginTone({ icon: "alibaba", id: "alibaba" }));
    assert.ok(MONOGRAM_TONES.includes(pluginTone(item)));
    assert.ok(MONOGRAM_TONES.includes(pluginTone({ id: "openai" })));
  });

  it("separates icons from ids, so a recolor does not silently move all tiles", () => {
    // A vendor identity (icon) is the seed when present; the fallback chain is
    // what an older payload without `icon` uses.
    assert.equal(pluginTone({ icon: "alibaba", id: "x" }), pluginTone({ icon: "alibaba", id: "y" }));
  });
});

describe("pluginFamilyFromTab", () => {
  it("keeps the detection deep link and treats everything else as channels", () => {
    assert.equal(pluginFamilyFromTab("detection"), "detection");
    assert.equal(pluginFamilyFromTab("channels"), "channels");
    assert.equal(pluginFamilyFromTab(""), "channels");
    assert.equal(pluginFamilyFromTab(null), "channels");
    assert.equal(pluginFamilyFromTab("prices"), "channels");
  });
});

describe("filterPlugins vendor identities", () => {
  const items = [
    { id: "alibaba", name: "Alibaba Bailian-China", name_zh: "阿里百炼-中国", icon: "alibaba", vendor: "Alibaba" },
    { id: "openai", name: "OpenAI", name_zh: "OpenAI", icon: "openai", vendor: "OpenAI" },
    { id: "secretmask", name: "Credential & PII masking", name_zh: "凭据与个人数据遮蔽" },
  ];

  it("matches the vendor line as well as the names and the id", () => {
    assert.deepEqual(filterPlugins(items, "alibaba").map((item) => item.id), ["alibaba"]);
    assert.deepEqual(filterPlugins(items, "阿里").map((item) => item.id), ["alibaba"]);
    assert.deepEqual(filterPlugins(items, "pii").map((item) => item.id), ["secretmask"]);
  });

  it("returns everything for an empty query", () => {
    assert.equal(filterPlugins(items, "").length, 3);
  });
});
