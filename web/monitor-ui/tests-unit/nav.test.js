import assert from "node:assert/strict";
import { describe, it } from "node:test";

import { NAV_GROUPS, navGroups } from "../src/lib/nav.ts";

/*
 * The rail is the only place every destination is declared, so its grouping is
 * pinned here: 监控 now carries 概览, 实时 and 流量 in one group (the former
 * 总览 and 流量 groups had a group label that repeated its only entry), and the
 * standalone routing destination stays in 配置, without turning sessions or
 * projects into extra rail entries or dropping an old destination.
 */
describe("navigation groups", () => {
  it("groups destinations into the four sections", () => {
    assert.deepEqual(
      NAV_GROUPS.map((group) => group.id),
      ["observe", "quality", "configure", "system"],
    );
  });

  it("keeps every old destination and adds routing to configure", () => {
    const destinations = NAV_GROUPS.flatMap((group) => group.items.map((item) => item.to));
    for (const destination of [
      "/overview",
      "/live",
      "/traces",
      "/events",
      "/audit",
      "/channels",
      "/models",
      "/routing",
      "/plugins",
      "/connect",
      "/system",
      "/about",
    ]) {
      assert.ok(destinations.includes(destination), `${destination} is reachable from the rail`);
    }
    const configure = NAV_GROUPS.find((group) => group.id === "configure");
    assert.ok(configure?.items.some((item) => item.to === "/routing"));
  });

  it("does not add sessions or projects as rail entries", () => {
    const destinations = NAV_GROUPS.flatMap((group) => group.items.map((item) => item.to));
    assert.ok(!destinations.includes("/sessions"));
    assert.ok(!destinations.includes("/projects"));
  });

  it("no longer aliases /routing to the channel entry", () => {
    const channels = NAV_GROUPS.flatMap((group) => group.items).find((item) => item.to === "/channels");
    assert.ok(channels);
    assert.ok(!(channels.legacyPaths ?? []).includes("/routing"));
  });

  it("hides admin-only destinations from non-admin users", () => {
    const destinations = navGroups({ role: "user" }).flatMap((group) => group.items.map((item) => item.to));
    assert.ok(!destinations.includes("/system"));
    assert.ok(!destinations.includes("/plugins"));
    assert.ok(destinations.includes("/routing"));
  });
});
