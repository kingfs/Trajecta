/*
 * The events inbox's URL and paging rules.
 *
 * The page's bug was not a wrong query parameter - it was a page that took the
 * API's `page` support and never sent one, so the 51st runtime exception could
 * not be reached. The tests below pin the two halves of that fix: the request
 * always carries `page` and `page_size=50`, and the pager's total is derived
 * from the server's `total` rather than from the rows on screen.
 */
import assert from "node:assert/strict";
import { describe, it } from "node:test";

import {
  DEFAULT_EVENT_STATUS,
  DEFAULT_EVENT_WINDOW,
  EVENT_PAGE_SIZE,
  EVENT_SEVERITY_OPTIONS,
  EVENT_STATUS_OPTIONS,
  buildEventQuery,
  currentEventFilter,
  eventActionDisabled,
  eventPage,
  eventSeverityTone,
  eventTotalPages,
  isDefaultEventFilterValue,
  selectedEvent,
} from "../src/lib/eventInbox.js";

const params = (search = "") => new URLSearchParams(search);

describe("event query", () => {
  it("always asks for page 1 at 50 rows and the inbox defaults", () => {
    const query = buildEventQuery(params(""));
    assert.equal(query.get("window"), DEFAULT_EVENT_WINDOW);
    assert.equal(query.get("status"), DEFAULT_EVENT_STATUS);
    assert.equal(query.get("page"), "1");
    assert.equal(query.get("page_size"), String(EVENT_PAGE_SIZE));
    assert.equal(EVENT_PAGE_SIZE, 50);
  });

  it("forwards the URL's page, so rows past 50 are reachable", () => {
    const query = buildEventQuery(params("?page=3"));
    assert.equal(query.get("page"), "3");
    assert.equal(eventPage(params("?page=3")), 3);
  });

  it("clamps a malformed page to 1", () => {
    assert.equal(eventPage(params("?page=abc")), 1);
    assert.equal(eventPage(params("?page=0")), 1);
    assert.equal(eventPage(params("?page=-7")), 1);
    assert.equal(eventPage(params("")), 1);
    assert.equal(buildEventQuery(params("?page=abc")).get("page"), "1");
  });

  it("passes the facet filters through and drops the 'all' placeholder", () => {
    const query = buildEventQuery(
      params("?severity=error&source=upstream&category=rate&q=gpt-5&status=all&window=7d"),
    );
    assert.equal(query.get("severity"), "error");
    assert.equal(query.get("source"), "upstream");
    assert.equal(query.get("category"), "rate");
    assert.equal(query.get("q"), "gpt-5");
    // `status=all` is a real filter, not the default: it must be sent as-is.
    assert.equal(query.get("status"), "all");
    assert.equal(query.get("window"), "7d");
    assert.equal(buildEventQuery(params("?severity=all&source=all")).get("severity"), null);
    assert.equal(buildEventQuery(params("?severity=all&source=all")).get("source"), null);
  });

  it("keeps the window default distinct from an explicit 'all'", () => {
    assert.equal(isDefaultEventFilterValue("window", "all"), true);
    assert.equal(isDefaultEventFilterValue("window", "7d"), false);
    assert.equal(isDefaultEventFilterValue("status", "unread"), true);
    assert.equal(isDefaultEventFilterValue("status", "all"), false);
    assert.equal(isDefaultEventFilterValue("severity", "all"), true);
  });

  it("only offers the vocabularies the backend emits", () => {
    assert.deepEqual(EVENT_STATUS_OPTIONS, ["unread", "read", "resolved", "ignored", "all"]);
    assert.deepEqual(EVENT_SEVERITY_OPTIONS, ["all", "critical", "error", "warning", "info"]);
  });
});

describe("event paging", () => {
  it("derives the total pages from the server total", () => {
    assert.equal(eventTotalPages(0), 1);
    assert.equal(eventTotalPages(1), 1);
    assert.equal(eventTotalPages(50), 1);
    assert.equal(eventTotalPages(51), 2);
    assert.equal(eventTotalPages(314), 7);
    assert.equal(eventTotalPages(Number.NaN), 1);
  });
});

describe("event selection", () => {
  const items = [{ id: "a" }, { id: "b" }];

  it("keeps the reader's selection while it is on the page", () => {
    assert.equal(selectedEvent(items, "b").id, "b");
  });

  it("falls back to the newest row when the selection is gone", () => {
    assert.equal(selectedEvent(items, "missing").id, "a");
    assert.equal(selectedEvent(items, "").id, "a");
    assert.equal(selectedEvent([], "a"), null);
    assert.equal(selectedEvent(null, "a"), null);
  });
});

describe("event vocabulary", () => {
  it("maps severities onto verdict tones, never onto a category hue", () => {
    assert.equal(eventSeverityTone("critical"), "danger");
    assert.equal(eventSeverityTone("error"), "danger");
    assert.equal(eventSeverityTone("warning"), "warning");
    assert.equal(eventSeverityTone("info"), "default");
    assert.equal(eventSeverityTone(undefined), "default");
  });

  it("disables an action that would not change the row's status", () => {
    assert.equal(eventActionDisabled({ status: "read" }, "read"), true);
    assert.equal(eventActionDisabled({ status: "unread" }, "read"), false);
    assert.equal(eventActionDisabled({ status: "resolved" }, "resolve"), true);
    assert.equal(eventActionDisabled({ status: "ignored" }, "ignore"), true);
    assert.equal(eventActionDisabled(null, "read"), true);
  });

  it("reads a filter's effective value with a fallback", () => {
    assert.equal(currentEventFilter(params(""), "status", "unread"), "unread");
    assert.equal(currentEventFilter(params("?status=all"), "status", "unread"), "all");
  });
});
