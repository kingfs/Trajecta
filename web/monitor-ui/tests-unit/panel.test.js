import assert from "node:assert/strict";
import { describe, it } from "node:test";

import {
  legacyPanelHeadClass,
  panelBodyClass,
  panelHeadClass,
  panelShellClass,
} from "../src/components/patterns/panel-classes.ts";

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

  it("keeps the pre-2.21 header string for the pages that still alias it", () => {
    assert.match(legacyPanelHeadClass, /px-5 py-4/);
  });

  it("shell carries the border token, not a shadow", () => {
    assert.match(panelShellClass, /border-border-subtle/);
    assert.doesNotMatch(panelShellClass, /shadow/);
  });
});
