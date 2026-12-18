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

  it("renders mobile cards below the md breakpoint when a hook is given", () => {
    assert.match(source, /renderMobileRow\?: \(row: T\) => ReactNode/);
    assert.match(source, /data-slot="data-table-mobile"/);
    assert.match(source, /md:hidden/);
    assert.match(source, /hidden md:table/);
  });

  it("has a pagination slot", () => {
    assert.match(source, /pagination\?: ReactNode/);
    assert.match(source, /data-slot="data-table-pagination"/);
  });
});

describe("DataTable interaction contract", () => {
  it("offers a sort control per sortable column", () => {
    assert.match(source, /sortValue\?/);
    assert.match(source, /aria-sort/);
  });

  it("keeps column visibility in local storage under a stable prefix", () => {
    assert.match(source, /trajecta\.monitor\.table\./);
    assert.match(source, /localStorage/);
  });

  it("persists density and offers both levels", () => {
    assert.match(source, /comfortable/);
    assert.match(source, /compact/);
  });

  it("renders a selection column only when selection is enabled", () => {
    assert.match(source, /\{selection \?/);
    assert.match(source, /toggleAllRowsSelected/);
  });

  it("shows a retry action for a failed read", () => {
    assert.match(source, /<ErrorState[^>]*onRetry=\{onRetry\}/);
  });
});
