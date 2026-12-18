import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { describe, it } from "node:test";

import {
  legacyPanelHeadClass,
  panelBodyClass,
  panelHeadClass,
  panelShellClass,
} from "../src/components/patterns/panel-classes.ts";

const source = readFileSync(new URL("../src/components/patterns/panel.tsx", import.meta.url), "utf8");

describe("panel geometry", () => {
  it("uses the token padding for the header and body", () => {
    assert.match(panelHeadClass, /--panel-pad/);
    assert.match(panelBodyClass(false), /--panel-pad/);
  });

  it("dense bodies use the compact spacing", () => {
    const dense = panelBodyClass(true);
    assert.match(dense, /gap-2/);
    assert.match(dense, /p-2/);
    assert.doesNotMatch(dense, /--panel-pad/);
  });

  it("appends a page class hook without losing the base", () => {
    assert.match(panelBodyClass(false, "min-h-0"), /min-h-0$/);
  });

  it("keeps the pre-migration header string for the pages that still alias it", () => {
    assert.match(legacyPanelHeadClass, /px-5 py-4/);
    assert.match(legacyPanelHeadClass, /panel-head/);
  });

  it("shell carries the border token, not a shadow", () => {
    assert.match(panelShellClass, /border-border-subtle/);
    assert.doesNotMatch(panelShellClass, /shadow/);
  });

  it("keeps the legacy panel hooks on the shared header", () => {
    assert.match(panelHeadClass, /panel-head/);
  });
});

describe("Panel component", () => {
  it("renders the header only when a title or actions exist", () => {
    assert.match(source, /\{title \|\| actions \? <PanelHead/);
  });

  it("opts into the dense body without changing the prop shape", () => {
    assert.match(source, /dense = false/);
    assert.match(source, /panelBodyClass\(dense, bodyClassName\)/);
  });

  it("drops the body padding for panels that own their layout", () => {
    assert.match(source, /flush = false/);
    assert.match(source, /flush \? bodyClassName/);
  });
});
