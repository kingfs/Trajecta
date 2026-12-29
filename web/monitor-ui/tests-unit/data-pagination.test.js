import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { describe, it } from "node:test";

import { clampPage, pageCount, pageFromDraft } from "../src/components/patterns/data-pagination-model.ts";

const rawSource = readFileSync(new URL("../src/components/patterns/data-pagination.tsx", import.meta.url), "utf8");
/** The rationale comment mentions the retired element by name; scan the code only. */
const source = rawSource.replace(/\/\*[\s\S]*?\*\//g, "").replace(/^\s*\/\/.*$/gm, "");

describe("DataPagination model", () => {
  it("treats an empty or invalid list as one page", () => {
    assert.equal(pageCount(0), 1);
    assert.equal(pageCount(-4), 1);
    assert.equal(pageCount(Number.NaN), 1);
    assert.equal(pageCount(6.9), 6);
    assert.equal(pageCount(7), 7);
  });

  it("clamps a page number into [1, totalPages] and floors fractions", () => {
    assert.equal(clampPage(0, 5), 1);
    assert.equal(clampPage(-3, 5), 1);
    assert.equal(clampPage(3, 5), 3);
    assert.equal(clampPage(99, 5), 5);
    assert.equal(clampPage(2.9, 5), 2);
    assert.equal(clampPage(Number.NaN, 5), 1);
  });

  it("turns the page draft into a valid page", () => {
    assert.equal(pageFromDraft("3", 8), 3);
    assert.equal(pageFromDraft(" 4 ", 8), 4);
    assert.equal(pageFromDraft("", 8), 1);
    assert.equal(pageFromDraft("abc", 8), 1);
    assert.equal(pageFromDraft("0", 8), 1);
    assert.equal(pageFromDraft("-2", 8), 1);
    assert.equal(pageFromDraft("999", 8), 8);
    assert.equal(pageFromDraft("3.8", 8), 3);
  });
});

describe("DataPagination markup contract", () => {
  it("uses a navigation landmark instead of a fieldset", () => {
    assert.match(source, /<nav/);
    assert.match(source, /aria-label=\{t\("common\.pagination"\)\}/);
    assert.doesNotMatch(source, /<fieldset/);
    assert.doesNotMatch(source, /<legend/);
  });

  it("labels every pager button from the locale", () => {
    for (const key of ["common.firstPage", "common.previous", "common.next", "common.lastPage"]) {
      assert.match(source, new RegExp(`aria-label=\\{t\\("${key.replace(".", "\\.")}"\\)\\}`), `${key} label missing`);
    }
    for (const icon of ["ChevronsLeft", "ChevronLeft", "ChevronRight", "ChevronsRight"]) {
      assert.match(source, new RegExp(`<${icon}\\b`), `${icon} icon missing`);
    }
  });

  it("keeps the page input labelled, compact, and committed on submit or blur", () => {
    assert.match(source, /aria-label=\{t\("common\.pageNumber"\)\}/);
    assert.match(source, /className="h-7 w-14[^"]*tabular-nums"/);
    assert.match(source, /type="number"/);
    assert.match(source, /<form onSubmit=\{commit\}/);
    assert.match(source, /onBlur=\{\(\) => commit\(\)\}/);
  });

  it("clamps the submitted page and preserves the total contract", () => {
    assert.match(source, /const next = pageFromDraft\(draft, pages\)/);
    assert.match(source, /if \(next !== page\)/);
    assert.match(source, /total === undefined \? null :/);
    assert.match(source, /t\("common\.total"\)/);
    assert.match(source, /formatCount\(total\)/);
  });

  it("supports the first/last shortcuts disabled at the ends", () => {
    assert.match(source, /onClick=\{\(\) => goTo\(1\)\}/);
    assert.match(source, /onClick=\{\(\) => goTo\(pages\)\}/);
    assert.match(source, /goTo\(current - 1\)/);
    assert.match(source, /goTo\(current \+ 1\)/);
  });
});
