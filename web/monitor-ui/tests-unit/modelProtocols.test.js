/*
 * The model protocol badges mirror the backend `modelSquareProtocols` rule:
 * detector interface keys fold into the normalised protocol vocabulary, the
 * available channels decide the set, and a model with no available channel
 * falls back to every declared channel.
 */
import assert from "node:assert/strict";
import { describe, it } from "node:test";

import { protocolsFromChannels } from "../src/features/models/protocols.ts";

describe("protocolsFromChannels", () => {
  it("folds the detector interface keys into the protocol vocabulary", () => {
    const protocols = protocolsFromChannels([
      {
        available: true,
        interfaces: {
          chat_completions: true,
          responses_via_chat: true,
          native_responses: true,
          messages: true,
          generate_content: true,
        },
      },
    ]);
    assert.deepEqual(protocols, ["chat_completions", "responses", "messages", "gemini"]);
  });

  it("prefers the available channels and ignores unavailable ones", () => {
    const protocols = protocolsFromChannels([
      { available: false, interfaces: { native_responses: true, messages: true } },
      { available: true, interfaces: { responses_via_chat: true } },
    ]);
    assert.deepEqual(protocols, ["chat_completions"]);
  });

  it("falls back to every declared channel when none is available", () => {
    const protocols = protocolsFromChannels([
      { available: false, interfaces: { messages: true } },
      { available: false, interfaces: { generate_content: true } },
    ]);
    assert.deepEqual(protocols, ["messages", "gemini"]);
  });

  it("returns an empty list when no channel declares an interface", () => {
    assert.deepEqual(protocolsFromChannels([]), []);
    assert.deepEqual(
      protocolsFromChannels([
        { available: true, interfaces: {} },
        { available: false, interfaces: null },
      ]),
      [],
    );
  });
});
