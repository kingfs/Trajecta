import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { describe, it } from "node:test";

import { DIALOG_WIDTH_PX, dialogWidth } from "../src/components/ui/dialog-model.ts";

const dialogSource = readFileSync(new URL("../src/components/ui/dialog.tsx", import.meta.url), "utf8");
const sheetSource = readFileSync(new URL("../src/components/ui/sheet.tsx", import.meta.url), "utf8");
const confirmSource = readFileSync(new URL("../src/components/patterns/confirm-dialog.tsx", import.meta.url), "utf8");

describe("Dialog sizes", () => {
  it("pins the four documented widths", () => {
    assert.equal(DIALOG_WIDTH_PX.sm, 480);
    assert.equal(DIALOG_WIDTH_PX.md, 560);
    assert.equal(DIALOG_WIDTH_PX.lg, 720);
    assert.equal(DIALOG_WIDTH_PX.xl, 920);
  });

  it("caps every size at 92vw", () => {
    for (const size of ["sm", "md", "lg", "xl"]) {
      assert.equal(dialogWidth(size), `min(${DIALOG_WIDTH_PX[size]}px, 92vw)`);
    }
    assert.equal(dialogWidth(undefined), "min(560px, 92vw)");
  });
});

describe("modal behaviour", () => {
  it("delegates Escape, focus trap and focus return to Radix", () => {
    // Radix Dialog provides those behaviours; the contract is that both the
    // dialog and the confirm dialog are built on it rather than on a div.
    assert.match(dialogSource, /DialogPrimitive\.Content/);
    assert.match(confirmSource, /AlertDialogContent/);
  });

  it("uses the z-index tokens instead of numeric arbitrary values", () => {
    assert.match(dialogSource, /var\(--z-overlay\)/);
    assert.match(dialogSource, /var\(--z-modal\)/);
    assert.match(sheetSource, /var\(--z-overlay\)/);
    assert.match(sheetSource, /var\(--z-modal\)/);
  });

  it("the sheet width comes from one token", () => {
    assert.match(sheetSource, /var\(--sheet-width\)/);
  });
});
