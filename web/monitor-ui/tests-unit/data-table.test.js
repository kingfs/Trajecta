import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { describe, it } from "node:test";

const source = readFileSync(new URL("../src/components/patterns/data-table.tsx", import.meta.url), "utf8");

describe("DataTable contract", () => {
  it("owns the three list states", () => {
    assert.match(source, /loading\?: boolean/);
    assert.match(source, /error\?: string \| null/);
    assert.match(source, /empty\?: ReactNode/);
  });

  it("makes rows activatable with a keyboard path", () => {
    assert.match(source, /onRowClick\?: \(row: T\) => void/);
    assert.match(source, /onKeyDown/);
  });

  it("renders mobile cards below 900px when a hook is given", () => {
    assert.match(source, /renderMobileRow\?: \(row: T\) => ReactNode/);
    assert.match(source, /data-slot="data-table-mobile"/);
    assert.match(source, /min-\[901px\]:hidden/);
    assert.match(source, /hidden min-\[901px\]:table/);
  });

  it("has a pagination slot", () => {
    assert.match(source, /pagination\?: ReactNode/);
    assert.match(source, /data-slot="data-table-pagination"/);
  });

  it("offers a sort control per sortable column", () => {
    assert.match(source, /sortValue\?/);
    assert.match(source, /aria-sort/);
  });

  it("renders sort headers as reset controls with a tooltip and a visible active state", () => {
    assert.match(source, /title=\{t\("common\.sortPageHint"\)\}/);
    assert.match(source, /appearance-none/);
    assert.match(source, /border-0 bg-transparent/);
    assert.match(source, /ArrowUp/);
    assert.match(source, /ArrowDown/);
    assert.match(source, /ArrowUpDown/);
  });

  it("can draw its own card frame inside a panel body", () => {
    assert.match(source, /framed\?: boolean/);
    assert.match(source, /overflow-hidden rounded-xl border border-border-subtle bg-card/);
  });

  it("keeps column visibility in local storage under a stable prefix", () => {
    assert.match(source, /trajecta\.monitor\.table\./);
    assert.match(source, /localStorage/);
  });

  it("persists density and offers both levels", () => {
    assert.match(source, /comfortable/);
    assert.match(source, /compact/);
  });

  it("shows a retry action for a failed read", () => {
    assert.match(source, /<ErrorState[^>]*onRetry=\{onRetry\}/);
  });
});
