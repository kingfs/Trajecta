import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { describe, it } from "node:test";

import { INLINE_TAG_VARIANT, inlineTagVariant } from "../src/components/patterns/badge-model.ts";

const VARIANTS = new Set([
  "default",
  "outline",
  "brand",
  "success",
  "warning",
  "danger",
  "info",
  "agent-user",
  "agent-reasoning",
  "agent-tool",
  "agent-assistant",
  "agent-mask",
  "live",
]);

describe("InlineTag tone mapping", () => {
  it("maps every legacy tone", () => {
    const tones = ["default", "green", "danger", "gold", "accent", "blue", "user", "reasoning", "tool", "assistant", "mask", "live"];
    for (const tone of tones) {
      assert.ok(inlineTagVariant(tone), `tone ${tone} has no variant`);
      assert.ok(VARIANTS.has(inlineTagVariant(tone)), `tone ${tone} maps to an unknown variant`);
    }
    assert.equal(Object.keys(INLINE_TAG_VARIANT).length, tones.length);
  });

  it("keeps the legacy visual mapping", () => {
    assert.equal(inlineTagVariant("green"), "success");
    assert.equal(inlineTagVariant("gold"), "warning");
    assert.equal(inlineTagVariant("blue"), "brand");
    assert.equal(inlineTagVariant("accent"), "brand");
    assert.equal(inlineTagVariant("user"), "agent-user");
  });
});

describe("Badge typography", () => {
  const source = readFileSync(new URL("../src/components/ui/badge.tsx", import.meta.url), "utf8");

  it("uses the caption token, never a fixed 10/11px size", () => {
    assert.match(source, /var\(--text-caption\)/);
    assert.doesNotMatch(source, /text-\[1[01]/);
  });

  it("keeps the legacy chip exports and routes the tone map through badge-model", () => {
    const badges = readFileSync(new URL("../src/components/patterns/badges.tsx", import.meta.url), "utf8");
    assert.match(badges, /from "\.\/badge-model"/);
    assert.match(badges, /export function InlineTag/);
    assert.match(badges, /export function Metric/);
    assert.match(badges, /export function TokenBadge/);
    assert.match(badges, /<Badge/);
  });
});
