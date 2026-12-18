import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { describe, it } from "node:test";

import enCommon from "../src/locales/en/common.ts";
import zhCommon from "../src/locales/zh-CN/common.ts";

const source = readFileSync(new URL("../src/components/MonitorErrorBoundary.tsx", import.meta.url), "utf8");
const app = readFileSync(new URL("../src/App.tsx", import.meta.url), "utf8");

describe("MonitorErrorBoundary", () => {
  it("captures render errors and resets before reloading", () => {
    assert.match(source, /getDerivedStateFromError/);
    assert.match(source, /private reset = \(\) => this\.setState\(\{ error: null \}\)/);
    assert.match(source, /this\.reset\(\);\s*\n\s*window\.location\.reload\(\)/);
  });

  it("renders translated copy and two recovery actions", () => {
    assert.match(source, /t\("common\.renderErrorTitle"\)/);
    assert.match(source, /t\("common\.renderErrorBody"\)/);
    assert.match(source, /t\("common\.retry"\)/);
    assert.match(source, /t\("common\.back"\)/);
    assert.match(source, /window\.history\.back\(\)/);
    assert.doesNotMatch(source, /Unable to render this page/);
  });

  it("ships the fallback copy in both languages", () => {
    for (const [language, table] of [
      ["en", enCommon],
      ["zh-CN", zhCommon],
    ]) {
      for (const key of ["common.renderErrorTitle", "common.renderErrorBody", "common.back", "common.retry"]) {
        assert.equal(typeof table[key], "string", `${language}/${key} is missing`);
        assert.notEqual(table[key].trim(), "", `${language}/${key} is empty`);
      }
    }
  });
});

describe("App error boundary", () => {
  it("mounts the shared boundary and resets it per pathname", () => {
    assert.match(app, /import \{ MonitorErrorBoundary \} from "@\/components\/MonitorErrorBoundary"/);
    assert.match(app, /<MonitorErrorBoundary key=\{location\.pathname\}>/);
    assert.doesNotMatch(app, /class MonitorErrorBoundary/);
    assert.doesNotMatch(app, /Unable to render this page/);
  });
});
