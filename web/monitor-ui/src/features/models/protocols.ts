import type { ModelInterfaces } from "@/lib/api/schemas";

/*
 * The wire-protocol badges a model exposes, mirroring the backend's
 * `modelSquareProtocols`: the available channels decide the set, falling back
 * to every declared channel when none is available. `interfaces` uses the
 * detector's own keys (`native_responses`, `responses_via_chat`,
 * `generate_content`), while the model views speak the normalised protocol
 * vocabulary (`responses`, `gemini`, ...), so the mapping lives here once.
 */
export const PROTOCOL_ORDER = ["chat_completions", "responses", "messages", "gemini"] as const;

export type ModelProtocol = (typeof PROTOCOL_ORDER)[number];

type ProtocolChannel = {
  available?: boolean;
  interfaces?: Partial<ModelInterfaces> | null;
};

function addProtocols(target: Set<ModelProtocol>, interfaces: Partial<ModelInterfaces> | null | undefined) {
  if (!interfaces) {
    return;
  }
  if (interfaces.chat_completions || interfaces.responses_via_chat) {
    target.add("chat_completions");
  }
  if (interfaces.native_responses) {
    target.add("responses");
  }
  if (interfaces.messages) {
    target.add("messages");
  }
  if (interfaces.generate_content) {
    target.add("gemini");
  }
}

export function protocolsFromChannels(channels: readonly ProtocolChannel[]): ModelProtocol[] {
  const available = new Set<ModelProtocol>();
  const all = new Set<ModelProtocol>();
  for (const channel of channels) {
    addProtocols(all, channel.interfaces);
    if (channel.available) {
      addProtocols(available, channel.interfaces);
    }
  }
  const selected = available.size ? available : all;
  return PROTOCOL_ORDER.filter((protocol) => selected.has(protocol));
}
