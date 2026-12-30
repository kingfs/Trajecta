import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { describe, it } from "node:test";

const detail = readFileSync(new URL("../src/features/channels/ChannelDetailPage.tsx", import.meta.url), "utf8");
const panel = readFileSync(new URL("../src/features/channels/ChannelCredentialsPanel.tsx", import.meta.url), "utf8");

describe("channel credentials panel", () => {
  it("remounts the panel when the channel id changes", () => {
    // The panel keeps add/edit drafts in local state, so the page keys it by
    // the channel id to reset that state on a route-level channel switch.
    assert.match(detail, /<ChannelCredentialsPanel\s+key=\{effectiveProviderID\}/);
  });

  it("selects the singular count key for a one-key pool", () => {
    assert.match(panel, /credentialCount === 1 \? "channelDetail\.credentialCountOne" : "channelDetail\.credentialCount"/);
  });

  it("marks an extra-key row busy while one of its writes is pending", () => {
    assert.match(panel, /aria-busy=\{rowBusy \? "true" : "false"\}/);
  });
});
