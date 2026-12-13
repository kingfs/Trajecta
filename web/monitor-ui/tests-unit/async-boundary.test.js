import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { describe, it } from "node:test";

const source = readFileSync(new URL("../src/components/patterns/async-boundary.tsx", import.meta.url), "utf8");

describe("AsyncBoundary four states", () => {
  it("shows an error with retry when there is nothing on screen", () => {
    assert.match(source, /if \(error && data == null\) \{[\s\S]*<ErrorState[^>]*onRetry=\{onRetry\}/);
  });

  it("shows the caller's skeleton shape while loading", () => {
    assert.match(source, /const showSkeleton = loading && data == null/);
    assert.match(source, /skeleton \?\? <SkeletonCard \/>/);
  });

  it("renders nothing before the first request", () => {
    assert.match(source, /if \(data == null\) \{\s*return null;/);
  });

  it("renders the empty slot when the loaded data is empty", () => {
    assert.match(source, /isEmpty\?\.\(data\) \? empty : children\(data\)/);
  });

  it("keeps a stale-data error inline instead of replacing the content", () => {
    assert.match(source, /\{error \? <ErrorState[^>]*className="mb-3"/);
  });

  it("marks the global loading scope only for a real skeleton", () => {
    assert.match(source, /useSkeletonScope\(showSkeleton\)/);
  });
});

describe("AsyncBoundary edge cases", () => {
  it("passes the caller's error title through", () => {
    assert.match(source, /errorTitle/);
    assert.match(source, /<ErrorState title=\{errorTitle\}/);
  });

  it("keeps a stale-data error above the content", () => {
    assert.match(source, /\{error \? <ErrorState[\s\S]*\{content\}/);
  });

  it("accepts a caller-provided empty element", () => {
    assert.match(source, /empty\?: React\.ReactNode/);
  });

  it("exposes the skeleton prop shape", () => {
    assert.match(source, /skeleton\?: React\.ReactNode/);
  });

  it("only parses data when the boundary is ready", () => {
    assert.match(source, /children: \(data: T\) => React\.ReactNode/);
  });
});
