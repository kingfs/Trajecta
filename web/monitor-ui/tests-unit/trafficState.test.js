/*
 * The traffic table's URL and storage round-trips.
 *
 * The three tabs share these helpers, and every one of them is state that a
 * reader can see: the page, the sort arrow, the row height, the active facet and
 * the columns. A helper that rounds a value the wrong way produces a view that
 * looks filtered but is not, so each direction is pinned separately.
 */
import assert from "node:assert/strict";
import { describe, it } from "node:test";

import {
  FACET_PARAMS,
  facetOfSearchParams,
  applyFacet,
  formatDensityParam,
  formatSortParam,
  normalizeColumnVisibility,
  parseDensityParam,
  parsePageParam,
  parseSortParam,
  readColumnVisibility,
  sanitizeSort,
  toggleColumnAndPersist,
  toCSV,
} from "../src/routes/traffic/table-state.js";

describe("page parameter", () => {
  it("defaults to the first page and rejects anything that is not a positive integer", () => {
    assert.equal(parsePageParam(null), 1);
    assert.equal(parsePageParam(""), 1);
    assert.equal(parsePageParam("0"), 1);
    assert.equal(parsePageParam("-3"), 1);
    assert.equal(parsePageParam("abc"), 1);
    assert.equal(parsePageParam("7"), 7);
  });
});

describe("sort parameter", () => {
  it("round-trips ascending and descending sorts through one token", () => {
    assert.deepEqual(parseSortParam("duration"), { columnId: "duration", direction: "asc" });
    assert.deepEqual(parseSortParam("-duration"), { columnId: "duration", direction: "desc" });
    assert.equal(formatSortParam(parseSortParam("-duration")), "-duration");
    assert.equal(formatSortParam(parseSortParam("model")), "model");
  });

  it("treats an empty or column-less value as unsorted", () => {
    assert.equal(parseSortParam(""), null);
    assert.equal(parseSortParam("-"), null);
    assert.equal(formatSortParam(null), "");
    assert.equal(formatSortParam({}), "");
  });

  it("drops a sort on a column the tab does not render", () => {
    assert.deepEqual(sanitizeSort(parseSortParam("-duration"), ["time", "duration"]), {
      columnId: "duration",
      direction: "desc",
    });
    assert.equal(sanitizeSort(parseSortParam("-endpoint"), ["time", "duration"]), null);
    assert.equal(sanitizeSort(null, ["time"]), null);
  });
});

describe("density parameter", () => {
  it("writes the default row height as an absent parameter", () => {
    assert.equal(parseDensityParam(null), "compact");
    assert.equal(parseDensityParam("comfortable"), "comfortable");
    assert.equal(parseDensityParam("anything-else"), "compact");
    assert.equal(formatDensityParam("compact"), "");
    assert.equal(formatDensityParam("comfortable"), "comfortable");
  });
});

describe("faceted chips", () => {
  it("maps each chip onto the list API filter it means", () => {
    const failed = applyFacet(new URLSearchParams("page=4"), "failed");
    assert.equal(failed.get("status"), "failed");
    assert.equal(failed.get("page"), null, "a new facet starts at the first page");

    const status429 = applyFacet(new URLSearchParams(""), "429");
    assert.equal(status429.get("status_code"), "429");

    const slow = applyFacet(new URLSearchParams(""), "slow");
    assert.equal(slow.get("min_duration_ms"), "5000");

    const stream = applyFacet(new URLSearchParams(""), "stream");
    assert.equal(stream.get("is_stream"), "1");
  });

  it("clears the other facets because one chip is active at a time", () => {
    const next = applyFacet(new URLSearchParams("status=failed&min_duration_ms=5000"), "429");
    for (const key of FACET_PARAMS) {
      if (key !== "status_code") {
        assert.equal(next.get(key), null, `${key} should be cleared`);
      }
    }
    assert.equal(next.get("status_code"), "429");
  });

  it("recovers the active chip from the URL and falls back to 全部", () => {
    assert.equal(facetOfSearchParams(new URLSearchParams("")), "all");
    assert.equal(facetOfSearchParams(new URLSearchParams("status=failed")), "failed");
    // The store aliases `error` onto `failed`, so an old link still lights the chip.
    assert.equal(facetOfSearchParams(new URLSearchParams("status=error")), "failed");
    assert.equal(facetOfSearchParams(new URLSearchParams("status_code=429")), "429");
    assert.equal(facetOfSearchParams(new URLSearchParams("min_duration_ms=5000")), "slow");
    assert.equal(facetOfSearchParams(new URLSearchParams("is_stream=1")), "stream");
  });

  it("leaves unrelated parameters alone when a chip is applied", () => {
    const next = applyFacet(new URLSearchParams("q=gpt-5&window=7d&tab=requests"), "slow");
    assert.equal(next.get("q"), "gpt-5");
    assert.equal(next.get("window"), "7d");
    assert.equal(next.get("tab"), "requests");
  });
});

describe("column visibility", () => {
  const columns = ["time", "model", "status"];

  it("keeps only deviations from visible and drops columns that no longer exist", () => {
    assert.deepEqual(normalizeColumnVisibility({ model: false, gone: false }, columns), { model: false });
    assert.deepEqual(normalizeColumnVisibility({ time: true }, columns), {});
  });

  it("refuses a stored map that hides every column", () => {
    assert.deepEqual(normalizeColumnVisibility({ time: false, model: false, status: false }, columns), {});
  });

  it("reads a corrupted or absent entry as the defaults", () => {
    const storage = {
      getItem: (key) => (key === "bad" ? "{not json" : null),
    };
    assert.deepEqual(readColumnVisibility(storage, "bad", columns), {});
    assert.deepEqual(readColumnVisibility(storage, "missing", columns), {});
    assert.deepEqual(readColumnVisibility(null, "missing", columns), {});
  });

  it("persists a toggle and refuses to hide the last visible column", () => {
    const writes = new Map();
    const storage = {
      getItem: (key) => writes.get(key) ?? null,
      setItem: (key, value) => writes.set(key, value),
    };
    let visibility = toggleColumnAndPersist(storage, "cols", {}, columns, "time");
    assert.deepEqual(visibility, { time: false });
    assert.deepEqual(JSON.parse(writes.get("cols")), { time: false });

    visibility = toggleColumnAndPersist(storage, "cols", visibility, columns, "model");
    assert.deepEqual(visibility, { time: false, model: false });
    // Hiding the third would leave nothing; the toggle is ignored and no write
    // is needed to undo it.
    visibility = toggleColumnAndPersist(storage, "cols", visibility, columns, "status");
    assert.deepEqual(visibility, { time: false, model: false });
  });
});

describe("CSV export", () => {
  it("quotes only the cells a spreadsheet would split", () => {
    const csv = toCSV(["model", "note"], [
      ["gpt-5", 'has "quotes", a comma\nand a newline'],
      ["qwen3", "plain"],
    ]);
    assert.equal(
      csv,
      'model,note\r\ngpt-5,"has ""quotes"", a comma\nand a newline"\r\nqwen3,plain',
    );
  });
});
