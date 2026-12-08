import assert from "node:assert/strict";
import { describe, it } from "node:test";

// Node strips the TypeScript annotations on import, so the table's state
// semantics are tested as the plain functions the component actually calls,
// with no bundler and no DOM.
import {
  DENSITY_ROW_HEIGHT,
  clampRowIndex,
  initialColumnVisibility,
  isColumnVisible,
  nextRowIndex,
  toggleColumnVisibility,
  toggleSort,
} from "../src/components/ui/data-table-logic.ts";

describe("toggleSort", () => {
  it("cycles a column through ascending, descending and unsorted", () => {
    const ascending = toggleSort(null, "time");
    assert.deepEqual(ascending, { columnId: "time", direction: "asc" });

    const descending = toggleSort(ascending, "time");
    assert.deepEqual(descending, { columnId: "time", direction: "desc" });

    assert.equal(toggleSort(descending, "time"), null);
  });

  it("starts another column at ascending instead of carrying the direction over", () => {
    assert.deepEqual(toggleSort({ columnId: "time", direction: "desc" }, "model"), {
      columnId: "model",
      direction: "asc",
    });
  });

  it("treats a missing sort as unsorted", () => {
    assert.deepEqual(toggleSort(undefined, "status"), { columnId: "status", direction: "asc" });
  });
});

describe("column visibility", () => {
  const columns = [{ id: "time" }, { id: "model" }, { id: "status", hidden: true }];

  it("records only the columns hidden by default", () => {
    assert.deepEqual(initialColumnVisibility(columns), { status: false });
  });

  it("reads a missing entry as visible", () => {
    assert.equal(isColumnVisible({}, "time"), true);
    assert.equal(isColumnVisible({ time: false }, "time"), false);
  });

  it("hides a visible column and shows it again", () => {
    const hidden = toggleColumnVisibility({}, ["time", "model"], "model");
    assert.deepEqual(hidden, { model: false });
    assert.deepEqual(toggleColumnVisibility(hidden, ["time", "model"], "model"), { model: true });
  });

  it("keeps the last visible column", () => {
    const current = { model: false };
    assert.equal(toggleColumnVisibility(current, ["time", "model"], "time"), current);
  });

  it("ignores an id the table does not know", () => {
    const current = { model: false };
    assert.equal(toggleColumnVisibility(current, ["time", "model"], "ghost"), current);
  });

  it("does not mutate the map it was given", () => {
    const current = { model: false };
    toggleColumnVisibility(current, ["time", "model"], "time");
    toggleColumnVisibility(current, ["time", "model"], "model");
    assert.deepEqual(current, { model: false });
  });
});

describe("nextRowIndex", () => {
  it("moves with both the arrow keys and the vim keys", () => {
    assert.equal(nextRowIndex("ArrowDown", 0, 5), 1);
    assert.equal(nextRowIndex("j", 0, 5), 1);
    assert.equal(nextRowIndex("ArrowUp", 2, 5), 1);
    assert.equal(nextRowIndex("k", 2, 5), 1);
  });

  it("jumps to the ends with Home and End", () => {
    assert.equal(nextRowIndex("Home", 3, 5), 0);
    assert.equal(nextRowIndex("End", 3, 5), 4);
  });

  it("pages by the viewport height", () => {
    assert.equal(nextRowIndex("PageDown", 2, 40, 12), 14);
    assert.equal(nextRowIndex("PageUp", 20, 40, 12), 8);
  });

  it("clamps at both ends", () => {
    assert.equal(nextRowIndex("ArrowDown", 4, 5), 4);
    assert.equal(nextRowIndex("ArrowUp", 0, 5), 0);
    assert.equal(nextRowIndex("PageDown", 38, 40, 12), 39);
    assert.equal(nextRowIndex("PageUp", 3, 40, 12), 0);
  });

  it("starts from a sane row when the cursor is unset", () => {
    assert.equal(nextRowIndex("ArrowDown", -1, 5), 1);
    assert.equal(nextRowIndex("End", -1, 5), 4);
  });

  it("returns null for keys the grid does not own and for an empty table", () => {
    assert.equal(nextRowIndex("Enter", 0, 5), null);
    assert.equal(nextRowIndex("Tab", 0, 5), null);
    assert.equal(nextRowIndex("ArrowDown", 0, 0), null);
  });
});

describe("clampRowIndex", () => {
  it("clamps and reports -1 for an empty table", () => {
    assert.equal(clampRowIndex(-3, 5), 0);
    assert.equal(clampRowIndex(99, 5), 4);
    assert.equal(clampRowIndex(2, 0), -1);
  });
});

describe("density", () => {
  // The design fixes these against the two tokens; the virtualizer needs
  // numbers, so a drift here is a layout bug rather than a style choice.
  it("matches --row-h and --row-h-comfortable", () => {
    assert.equal(DENSITY_ROW_HEIGHT.compact, 36);
    assert.equal(DENSITY_ROW_HEIGHT.comfortable, 44);
  });
});
