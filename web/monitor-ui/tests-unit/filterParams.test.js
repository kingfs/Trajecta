import assert from "node:assert/strict";
import { describe, it } from "node:test";

import {
  TRAFFIC_FILTER_KEYS,
  appendTrafficFilters,
  emptyTrafficFilters,
  multiParamKey,
  normalizeFilterValues,
  readMultiParam,
  readTrafficFilters,
  sameFilterSelections,
  withoutMultiValue,
  withoutParams,
  withMultiParam,
} from "../src/lib/filterParams.ts";

/*
 * The multi-select filters live in the URL as repeated parameters. These cases
 * pin the read/write rule the two traffic tabs share: trim and de-duplicate,
 * keep unrelated parameters, and reset the page whenever a filter changes.
 */

function params(search) {
  return new URLSearchParams(search);
}

describe("reading multi-value filter parameters", () => {
  it("reads repeated parameters in first-seen order", () => {
    assert.deepEqual(readMultiParam(params("channel=a&channel=b&channel=c"), "channel"), ["a", "b", "c"]);
  });

  it("accepts a comma-separated value and merges it with repeated ones", () => {
    assert.deepEqual(readMultiParam(params("channel=a,b&channel=c"), "channel"), ["a", "b", "c"]);
  });

  it("trims, drops empties and de-duplicates", () => {
    assert.deepEqual(
      readMultiParam(params("provider=+openai+&provider=openai&provider=&provider=azure"), "provider"),
      ["openai", "azure"],
    );
    assert.deepEqual(readMultiParam(params("model=a,,a,b"), "model"), ["a", "b"]);
  });

  it("returns an empty list for an absent parameter", () => {
    assert.deepEqual(readMultiParam(params("q=gpt"), "model"), []);
  });

  it("reads every traffic filter key at once", () => {
    const all = readTrafficFilters(
      params("channel=c1&channel=c2&model=gpt-5&provider=openai&harness=claude-code&observation=parsed,failed&q=search"),
    );
    assert.deepEqual(all.channel, ["c1", "c2"]);
    assert.deepEqual(all.model, ["gpt-5"]);
    assert.deepEqual(all.provider, ["openai"]);
    assert.deepEqual(all.harness, ["claude-code"]);
    assert.deepEqual(all.observation, ["parsed", "failed"]);
    assert.deepEqual(Object.keys(all), [...TRAFFIC_FILTER_KEYS]);
  });
});

describe("writing multi-value filter parameters", () => {
  it("replaces a parameter with repeated values and keeps the other parameters", () => {
    const next = withMultiParam(params("window=7d&q=gpt&channel=old&page=4"), "channel", ["c1", "c2"]);
    assert.deepEqual(next.getAll("channel"), ["c1", "c2"]);
    assert.equal(next.get("window"), "7d");
    assert.equal(next.get("q"), "gpt");
    // Changing the filter invalidates the page.
    assert.equal(next.get("page"), null);
  });

  it("normalizes values when writing", () => {
    const next = withMultiParam(params("page=2"), "model", [" gpt-5 ", "gpt-5", "", "gpt-4"]);
    assert.deepEqual(next.getAll("model"), ["gpt-5", "gpt-4"]);
    assert.equal(next.get("page"), null);
  });

  it("writes an empty selection by dropping the parameter", () => {
    const next = withMultiParam(params("model=gpt-5&page=3&window=all"), "model", []);
    assert.equal(next.has("model"), false);
    assert.equal(next.get("window"), "all");
    assert.equal(next.get("page"), null);
  });

  it("does not reset the page when the selection is unchanged", () => {
    const next = withMultiParam(params("channel=b&channel=a&page=3"), "channel", ["b", "a"]);
    assert.equal(next.get("page"), "3");
    assert.deepEqual(next.getAll("channel"), ["b", "a"]);
  });

  it("can be asked not to reset the page", () => {
    const next = withMultiParam(params("page=3"), "harness", ["codex"], { resetPage: false });
    assert.equal(next.get("page"), "3");
  });
});

describe("removing one chip", () => {
  it("removes only that value and resets the page", () => {
    const next = withoutMultiValue(params("channel=a&channel=b&channel=c&window=7d&page=5"), "channel", "b");
    assert.deepEqual(next.getAll("channel"), ["a", "c"]);
    assert.equal(next.get("window"), "7d");
    assert.equal(next.get("page"), null);
  });

  it("drops the parameter entirely when the last value is removed", () => {
    const next = withoutMultiValue(params("channel=a&q=gpt&page=2"), "channel", "a");
    assert.equal(next.has("channel"), false);
    assert.equal(next.get("q"), "gpt");
    assert.equal(next.get("page"), null);
  });

  it("leaves the page alone when the value was not selected", () => {
    const next = withoutMultiValue(params("channel=a&page=2"), "channel", "missing");
    assert.deepEqual(next.getAll("channel"), ["a"]);
    assert.equal(next.get("page"), "2");
  });

  it("deletes single-valued parameters and keeps the window", () => {
    const next = withoutParams(params("q=gpt&project=p1&window=7d&page=4"), ["q", "project"]);
    assert.equal(next.has("q"), false);
    assert.equal(next.has("project"), false);
    assert.equal(next.get("window"), "7d");
    assert.equal(next.get("page"), null);
  });
});

describe("building list requests", () => {
  it("appends every selected value as a repeated parameter and skips UI-only parameters", () => {
    const request = new URLSearchParams({ page: "2", page_size: "50" });
    appendTrafficFilters(
      request,
      params("channel=a&channel=b&model=gpt-5,gpt-4&provider=openai&harness=codex&observation=failed&q=search&project=p1&window=7d&page=9"),
    );
    assert.deepEqual(request.getAll("channel"), ["a", "b"]);
    assert.deepEqual(request.getAll("model"), ["gpt-5", "gpt-4"]);
    assert.deepEqual(request.getAll("provider"), ["openai"]);
    assert.deepEqual(request.getAll("harness"), ["codex"]);
    assert.deepEqual(request.getAll("observation"), ["failed"]);
    assert.equal(request.get("q"), null);
    assert.equal(request.get("project"), null);
    assert.equal(request.get("window"), null);
    assert.equal(request.get("page"), "2");
  });
});

describe("normalizeFilterValues / multiParamKey", () => {
  it("trims, drops empties and de-duplicates", () => {
    assert.deepEqual(normalizeFilterValues([" a ", "", "a", "b"]), ["a", "b"]);
  });

  it("builds a stable identity for a value list", () => {
    assert.equal(multiParamKey(["a", "b"]), '["a","b"]');
    assert.notEqual(multiParamKey(["a", "b"]), multiParamKey(["b", "a"]));
  });
});

describe("selection state helpers", () => {
  it("builds an all-empty selection with one list per facet", () => {
    const empty = emptyTrafficFilters();
    assert.deepEqual(Object.keys(empty), [...TRAFFIC_FILTER_KEYS]);
    for (const key of TRAFFIC_FILTER_KEYS) {
      assert.deepEqual(empty[key], []);
    }
  });

  it("compares selections by content, not array identity", () => {
    const first = readTrafficFilters(params("channel=a&channel=b&model=gpt-5&q=ignored&window=7d"));
    const second = readTrafficFilters(params("model=gpt-5&channel=a&channel=b"));
    assert.equal(sameFilterSelections(first, second), true);
    assert.equal(sameFilterSelections(first, emptyTrafficFilters()), false);
    assert.equal(sameFilterSelections(emptyTrafficFilters(), emptyTrafficFilters()), true);
  });

  it("treats a different order as a different selection", () => {
    const first = readTrafficFilters(params("channel=a&channel=b"));
    const second = readTrafficFilters(params("channel=b&channel=a"));
    assert.equal(sameFilterSelections(first, second), false);
  });
});
