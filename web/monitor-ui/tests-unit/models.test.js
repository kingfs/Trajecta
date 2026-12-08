/*
 * Unit tests for the Console 2.0 model-square and model-detail projections.
 *
 * The interesting part of these helpers is the distinction the page has to draw
 * between "no data" and "a bad number": a model with no traffic must not render
 * a fabricated 0% success rate, a channel must say why it cannot serve a model,
 * and the availability count must come from the server's own split rather than
 * from the number of channel rows.
 */
import assert from "node:assert/strict";
import { describe, it } from "node:test";

import {
  channelAvailability,
  modelBehaviorChips,
  modelCapabilityChips,
  modelChannelCounts,
  modelFactsLinks,
  modelModalityChips,
  modelProtocolLabels,
  modelTraffic7d,
  modelVendorLabel,
  safeExternalURL,
  trafficSuccessTone,
} from "../src/lib/modelFacts.js";

const translate = (key) => `t:${key}`;

describe("modelTraffic7d", () => {
  it("projects the 7-day aggregate the API reports", () => {
    const traffic = modelTraffic7d({ request_count_7d: 1200, success_rate_7d: 0.982, avg_duration_ms_7d: 840 });
    assert.deepEqual(traffic, { requestCount: 1200, hasTraffic: true, successRate: 0.982, avgDurationMs: 840 });
  });

  it("treats a model with no requests as no traffic, not a 0% success rate", () => {
    const traffic = modelTraffic7d({ request_count_7d: 0, success_rate_7d: 0, avg_duration_ms_7d: 0 });
    assert.equal(traffic.hasTraffic, false);
    assert.equal(traffic.successRate, 0);
    assert.equal(traffic.avgDurationMs, 0);
  });

  it("degrades on a missing or malformed payload", () => {
    assert.deepEqual(modelTraffic7d(null), {
      requestCount: 0,
      hasTraffic: false,
      successRate: 0,
      avgDurationMs: 0,
    });
    const clamped = modelTraffic7d({ request_count_7d: 3, success_rate_7d: 4.2, avg_duration_ms_7d: -5 });
    assert.equal(clamped.successRate, 1);
    assert.equal(clamped.avgDurationMs, 0);
    assert.equal(modelTraffic7d({ request_count_7d: 3, success_rate_7d: -1 }).successRate, 0);
  });
});

describe("trafficSuccessTone", () => {
  it("separates healthy, degraded and failing rates", () => {
    assert.equal(trafficSuccessTone(1), "success");
    assert.equal(trafficSuccessTone(0.99), "success");
    assert.equal(trafficSuccessTone(0.98), "warning");
    assert.equal(trafficSuccessTone(0.95), "warning");
    assert.equal(trafficSuccessTone(0.9), "danger");
    assert.equal(trafficSuccessTone(Number.NaN), "default");
  });
});

describe("modelChannelCounts", () => {
  it("uses the API's available/total split instead of the channel rows", () => {
    const counts = modelChannelCounts({
      available_channel_count: 1,
      channel_count: 3,
      channels: [{}, {}, {}, {}, {}],
    });
    assert.deepEqual(counts, { available: 1, total: 3 });
  });

  it("never reports a negative count", () => {
    assert.deepEqual(modelChannelCounts({ available_channel_count: -2 }), { available: 0, total: 0 });
    assert.deepEqual(modelChannelCounts(null), { available: 0, total: 0 });
  });
});

describe("channelAvailability", () => {
  it("reports an available channel with no reason", () => {
    assert.deepEqual(channelAvailability({ available: true, channel_enabled: true }), {
      available: true,
      reasonKey: null,
    });
  });

  it("gives each blocked state its own reason", () => {
    assert.equal(channelAvailability({ available: false, channel_enabled: false, state: "enabled" }).reasonKey, "models.channelDisabled");
    assert.equal(channelAvailability({ available: false, channel_enabled: true, state: "disabled" }).reasonKey, "models.reasonModelDisabled");
    assert.equal(channelAvailability({ available: false, channel_enabled: true, state: "removed" }).reasonKey, "models.reasonModelRemoved");
    assert.equal(channelAvailability({ available: false, channel_enabled: true, state: "unverified" }).reasonKey, "models.reasonUnroutable");
    assert.equal(channelAvailability({ available: false, source: "trace", state: "removed" }).reasonKey, "models.reasonHistoryOnly");
  });
});

describe("modelVendorLabel", () => {
  it("prefers the catalogue provider over the channel preset", () => {
    const item = { channels: [{ provider_preset: "azure" }] };
    assert.equal(modelVendorLabel(item, { provider: "OpenAI" }), "OpenAI");
    assert.equal(modelVendorLabel(item, null), "azure");
    assert.equal(modelVendorLabel({ channels: [{}] }, null), "");
    assert.equal(modelVendorLabel(null, null), "");
  });
});

describe("modelProtocolLabels", () => {
  it("renders wire protocol names as prose labels", () => {
    assert.deepEqual(modelProtocolLabels({ protocols: ["chat_completions", "responses", "messages", "gemini"] }), [
      "Chat Completions",
      "Responses",
      "Messages",
      "Gemini",
    ]);
    assert.deepEqual(modelProtocolLabels({}), []);
  });
});

describe("capability chips", () => {
  const facts = { capabilities: ["TextIn", "Chat", "ImageIn", "FunctionCall", "Telepathy"] };

  it("keeps the union in its catalogue order", () => {
    assert.deepEqual(modelCapabilityChips(facts, translate), [
      "t:models.capability.imageIn",
      "t:models.capability.functionCall",
      "Telepathy",
    ]);
  });

  it("splits modalities from call capabilities without losing an unknown bit", () => {
    assert.deepEqual(modelModalityChips(facts, translate), ["t:models.capability.imageIn"]);
    assert.deepEqual(modelBehaviorChips(facts, translate), ["t:models.capability.functionCall", "Telepathy"]);
    assert.deepEqual(modelModalityChips(null, translate), []);
    assert.deepEqual(modelBehaviorChips(null, translate), []);
  });
});

describe("modelFactsLinks", () => {
  it("keeps only http(s) links and drops the rest", () => {
    assert.deepEqual(modelFactsLinks({ official_url: "https://example.com", model_card_url: "javascript:alert(1)" }), {
      official: "https://example.com",
      modelCard: "",
    });
    assert.deepEqual(modelFactsLinks(null), { official: "", modelCard: "" });
    assert.equal(safeExternalURL("ftp://example.com"), "");
  });
});
