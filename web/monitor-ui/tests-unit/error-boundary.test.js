import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { describe, it } from "node:test";

const source = readFileSync(new URL("../src/components/MonitorErrorBoundary.tsx", import.meta.url), "utf8");
const app = readFileSync(new URL("../src/App.tsx", import.meta.url), "utf8");

describe("MonitorErrorBoundary", () => {
  it("captures render errors and resets before reloading", () => {
    assert.match(source, /getDerivedStateFromError/);
    assert.match(source, /this\.reset\(\);\s*\n\s*window\.location\.reload\(\)/);
  });

  it("renders translated copy and two recovery actions", () => {
    assert.match(source, /t\("common\.renderErrorTitle"\)/);
    assert.match(source, /t\("common\.retry"\)/);
    assert.match(source, /t\("common\.back"\)/);
    assert.doesNotMatch(source, /Unable to render this page(?!")/);
  });

  it("App mounts the shared boundary", () => {
    assert.match(app, /MonitorErrorBoundary/);
    assert.doesNotMatch(app, /Unable to render this page/);
  });
});
