import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { describe, it } from "node:test";

const tokens = readFileSync(new URL("../src/styles/tokens.css", import.meta.url), "utf8");
const tailwind = readFileSync(new URL("../src/styles/tailwind.css", import.meta.url), "utf8");

describe("design-system tokens", () => {
  it("declares the type, spacing, stacking, control, row and sheet tokens", () => {
    for (const name of [
      "--text-caption",
      "--text-body-sm",
      "--text-body",
      "--text-body-lg",
      "--text-title",
      "--text-heading",
      "--text-display",
      "--page-pad-x",
      "--panel-pad",
      "--section-gap",
      "--z-overlay",
      "--z-modal",
      "--control-sm",
      "--control-md",
      "--control-lg",
      "--control-touch",
      "--row-compact",
      "--row",
      "--sheet-width",
      "--focus-ring",
    ]) {
      assert.match(tokens, new RegExp(`${name}:`), `${name} is missing from tokens.css`);
    }
  });

  it("keeps the legacy type and space names alongside the new scale", () => {
    assert.match(tokens, /--text-xs:/);
    assert.match(tokens, /--text-2xl:/);
    assert.match(tokens, /--space-4:/);
  });

  it("does not redefine the global Tailwind breakpoints", () => {
    assert.doesNotMatch(tailwind, /--breakpoint-/);
  });
});
