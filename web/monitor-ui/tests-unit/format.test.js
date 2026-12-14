import assert from "node:assert/strict";
import { describe, it } from "node:test";

import {
  formatBytes,
  formatCurrency,
  formatDateTime,
  formatDuration,
  formatNumber,
  formatPercent,
  formatRelative,
  formatTokens,
} from "../src/lib/format.ts";

describe("formatNumber", () => {
  it("groups thousands", () => assert.equal(formatNumber(1234567), "1,234,567"));
  it("keeps zero", () => assert.equal(formatNumber(0), "0"));
  it("renders the fallback for null/undefined/NaN", () => {
    assert.equal(formatNumber(null), "—");
    assert.equal(formatNumber(undefined, "-"), "-");
    assert.equal(formatNumber(Number.NaN), "—");
  });
});

describe("formatPercent", () => {
  it("scales a ratio", () => assert.equal(formatPercent(0.996), "99.6%"));
  it("keeps zero", () => assert.equal(formatPercent(0), "0.0%"));
  it("honours digits", () => assert.equal(formatPercent(0.5, 0), "50%"));
  it("falls back", () => assert.equal(formatPercent(null), "—"));
});

describe("formatDuration", () => {
  it("keeps milliseconds below a second", () => assert.equal(formatDuration(950), "950ms"));
  it("uses seconds", () => assert.equal(formatDuration(1234), "1.23s"));
  it("uses minutes above 60s", () => assert.equal(formatDuration(65_000), "1m 5s"));
  it("keeps zero", () => assert.equal(formatDuration(0), "0ms"));
  it("falls back", () => assert.equal(formatDuration(undefined), "—"));
});

describe("formatBytes", () => {
  it("scales to KiB/MiB", () => {
    assert.equal(formatBytes(512), "512 B");
    assert.equal(formatBytes(1536), "1.5 KiB");
    assert.equal(formatBytes(5 * 1024 * 1024), "5.0 MiB");
  });
  it("keeps zero", () => assert.equal(formatBytes(0), "0 B"));
  it("falls back", () => assert.equal(formatBytes(null), "—"));
});

describe("formatTokens", () => {
  it("scales K/M", () => {
    assert.equal(formatTokens(999), "999");
    assert.equal(formatTokens(12_345), "12.3K");
    assert.equal(formatTokens(2_500_000), "2.5M");
  });
  it("keeps zero", () => assert.equal(formatTokens(0), "0"));
  it("falls back", () => assert.equal(formatTokens(undefined), "—"));
});

describe("formatDateTime", () => {
  it("formats an ISO timestamp", () => {
    assert.match(formatDateTime("2026-12-12T08:00:00Z"), /2026/);
  });
  it("falls back for invalid input", () => {
    assert.equal(formatDateTime("not-a-date"), "—");
    assert.equal(formatDateTime(null), "—");
  });
});

describe("formatRelative", () => {
  const now = new Date("2026-12-12T12:00:00Z");
  it("uses relative words", () => {
    assert.equal(formatRelative("2026-12-12T11:59:40Z", now), "just now");
    assert.equal(formatRelative("2026-12-12T11:55:00Z", now), "5 minutes ago");
    assert.equal(formatRelative("2026-12-11T12:00:00Z", now), "1 day ago");
  });
  it("falls back", () => assert.equal(formatRelative(null, now), "—"));
});

describe("formatCurrency", () => {
  it("reads minor units", () => assert.equal(formatCurrency(1234), "$12.34"));
  it("keeps zero", () => assert.equal(formatCurrency(0), "$0.00"));
  it("falls back", () => assert.equal(formatCurrency(null), "—"));
});
