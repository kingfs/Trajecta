import assert from "node:assert/strict";
import { describe, it } from "node:test";

import { NAV_GROUPS, navGroups } from "../src/lib/nav.ts";

describe("navigation model", () => {
  it("draws exactly five groups", () => {
    assert.deepEqual(
      NAV_GROUPS.map((group) => group.id),
      ["overview", "traces", "quality", "configure", "system"],
    );
  });

  it("keeps every destination on a real address", () => {
    const paths = NAV_GROUPS.flatMap((group) => group.items.map((item) => item.to));
    assert.deepEqual(paths, [
      "/overview",
      "/live",
      "/traces",
      "/sessions",
      "/projects",
      "/audit",
      "/events",
      "/channels",
      "/models",
      "/routing",
      "/plugins",
      "/connect",
      "/system",
      "/about",
    ]);
  });

  it("keeps the old addresses reachable through redirects", () => {
    const legacy = new Set(NAV_GROUPS.flatMap((group) => group.items.flatMap((item) => item.legacyPaths || [])));
    for (const path of ["/requests", "/providers"]) {
      assert.ok(legacy.has(path), `missing legacy path ${path}`);
    }
    // /routing is a real destination again (Task 3.30), not a legacy redirect.
    const destinations = new Set(NAV_GROUPS.flatMap((group) => group.items.map((item) => item.to)));
    assert.ok(destinations.has("/routing"));
  });

  it("hides admin-only destinations from a non-admin", () => {
    const groups = navGroups({ role: "viewer" });
    const paths = groups.flatMap((group) => group.items.map((item) => item.to));
    assert.ok(!paths.includes("/system"));
    assert.ok(!paths.includes("/plugins"));
  });
});
