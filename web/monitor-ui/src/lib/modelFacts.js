/*
 * Model-catalogue presentation helpers.
 *
 * The model square and the model detail page render the same Argus record, and
 * both have to answer the same three questions about it: what is this model
 * called in a UI (the registry name is "Provider: Model"), which localized
 * description to show, and which capability bits are worth a chip. Keeping the
 * answers here is what stops the two screens from drifting - the square once
 * showed the raw bit names and the detail page would have been the second
 * place to translate them.
 */

import { protocolLabel } from "./modelTest.js";

// The raw Argus capability names describe modalities and call surfaces. Text-in
// and text-out are true of every chat model and the "Chat" bit adds nothing a
// reader does not already assume, so only the discriminating bits are shown.
const HIDDEN_CAPABILITIES = new Set(["TextIn", "TextOut", "Chat", "SystemPrompt"]);

// The modality bits are split out of the capability list on the detail page:
// "takes images" and "can call tools" answer different questions, so they get
// their own row under their own label instead of one undifferentiated chip run.
const MODALITY_CAPABILITIES = new Set([
  "ImageIn",
  "ImageOut",
  "AudioIn",
  "AudioOut",
  "VideoIn",
  "VideoOut",
  "FileIn",
  "FileOut",
  "Multimodal",
]);

const CAPABILITY_LABELS = {
  ImageIn: "models.capability.imageIn",
  ImageOut: "models.capability.imageOut",
  AudioIn: "models.capability.audioIn",
  AudioOut: "models.capability.audioOut",
  VideoIn: "models.capability.videoIn",
  VideoOut: "models.capability.videoOut",
  FileIn: "models.capability.fileIn",
  FileOut: "models.capability.fileOut",
  FunctionCall: "models.capability.functionCall",
  JsonMode: "models.capability.jsonMode",
  Embedding: "models.capability.embedding",
  Rerank: "models.capability.rerank",
  TTS: "models.capability.tts",
  ASR: "models.capability.asr",
  Multimodal: "models.capability.multimodal",
};

// Argus names are "Provider: Model", which repeats the provider line above the
// title. Strip that prefix when it is the provider we are already showing.
export function modelDisplayName(item, facts) {
  if (!facts) {
    return item.display_name && item.display_name !== item.model ? item.display_name : item.model;
  }
  let name = (facts.name || "").trim();
  const prefix = `${facts.provider}:`;
  if (name.startsWith(prefix)) {
    name = name.slice(prefix.length).trim();
  }
  return name || item.display_name || item.model;
}

export function modelDescription(facts, language) {
  if (!facts) {
    return "";
  }
  const primary = language === "zh-CN" ? facts.description_cn : facts.description;
  return (primary || facts.description || facts.description_cn || facts.summary || "").trim();
}

export function modelCapabilityChips(facts, t) {
  return visibleCapabilities(facts).map((capability) => capabilityChip(capability, t));
}

export function modelModalityChips(facts, t) {
  return visibleCapabilities(facts)
    .filter((capability) => MODALITY_CAPABILITIES.has(capability))
    .map((capability) => capabilityChip(capability, t));
}

export function modelBehaviorChips(facts, t) {
  return visibleCapabilities(facts)
    .filter((capability) => !MODALITY_CAPABILITIES.has(capability))
    .map((capability) => capabilityChip(capability, t));
}

export function maxChannelValue(channels, key) {
  let max = 0;
  for (const channel of channels || []) {
    const value = Number(channel[key] || 0);
    if (value > max) {
      max = value;
    }
  }
  return max;
}

export function modelContextWindow(facts, channels) {
  return Number(facts?.context_length || 0) || maxChannelValue(channels, "context_window");
}

export function modelMaxOutput(facts, channels) {
  return Number(facts?.max_output || 0) || maxChannelValue(channels, "max_output_tokens");
}

// Catalogue links are rendered as anchors. The registry's URLs come from a
// reviewed dependency, but a link is still attacker-shaped input from the
// browser's point of view, so only http(s) survives; anything else is treated
// as no link at all rather than as a clickable javascript: URL.
export function safeExternalURL(value) {
  const url = String(value || "").trim();
  return /^https?:\/\//i.test(url) ? url : "";
}

// The catalogue's two external links, pre-validated so a caller renders can
// pass them straight to an anchor and never has to re-check the scheme.
export function modelFactsLinks(facts) {
  return {
    official: safeExternalURL(facts?.official_url),
    modelCard: safeExternalURL(facts?.model_card_url),
  };
}

// ---------------------------------------------------------------------------
// 7-day traffic
//
// `/api/model-square` reports the model's own client traffic over a fixed week
// (success_rate_7d / request_count_7d / avg_duration_ms_7d). The card must tell
// "zero requests" apart from "100% failed": with no requests there is no rate
// to show at all, and the card says "no traffic in 7d" instead of inventing 0%.
// ---------------------------------------------------------------------------

function nonNegativeNumber(value) {
  const number = Number(value);
  return Number.isFinite(number) && number > 0 ? number : 0;
}

export function modelTraffic7d(item) {
  const requestCount = nonNegativeNumber(item?.request_count_7d);
  const hasTraffic = requestCount > 0;
  const rawRate = Number(item?.success_rate_7d);
  return {
    requestCount,
    hasTraffic,
    // The API returns the rate as a ratio; clamping keeps a bad payload from
    // rendering a negative or >100% figure.
    successRate: hasTraffic && Number.isFinite(rawRate) ? Math.min(1, Math.max(0, rawRate)) : 0,
    avgDurationMs: hasTraffic ? nonNegativeNumber(item?.avg_duration_ms_7d) : 0,
  };
}

// A success rate is a status, so it may use a status colour - unlike a category
// (a protocol, a vendor), which never borrows one.
export function trafficSuccessTone(successRate) {
  const rate = Number(successRate);
  if (!Number.isFinite(rate)) {
    return "default";
  }
  if (rate >= 0.99) {
    return "success";
  }
  if (rate >= 0.95) {
    return "warning";
  }
  return "danger";
}

// ---------------------------------------------------------------------------
// Availability
//
// The square and the detail page both need "can this channel serve the model",
// and when it cannot, why. The API already separates the two counts and carries
// the channel/model state that explains the answer; the projection lives here so
// the card and the detail list cannot disagree about it.
// ---------------------------------------------------------------------------

export function modelChannelCounts(item) {
  // Deliberately the API's own numbers. `channels.length` is the number of
  // channel-model rows, which includes disabled channels and disabled models;
  // using it as the denominator would make "3 of 5" look healthy while two of
  // the five cannot serve anything.
  return {
    available: nonNegativeNumber(item?.available_channel_count),
    total: nonNegativeNumber(item?.channel_count),
  };
}

export function channelAvailability(channel) {
  if (!channel) {
    return { available: false, reasonKey: "models.reasonUnroutable" };
  }
  if (channel.available) {
    return { available: true, reasonKey: null };
  }
  // A model that only appears in traffic has no channel-model row yet, so it
  // is neither disabled nor removed: it is simply not configured, and the fix
  // is to add it on the channel.
  if (channel.source === "trace") {
    return { available: false, reasonKey: "models.reasonHistoryOnly" };
  }
  if (!channel.channel_enabled) {
    return { available: false, reasonKey: "models.channelDisabled" };
  }
  switch (channel.state) {
    case "disabled":
      return { available: false, reasonKey: "models.reasonModelDisabled" };
    case "removed":
      return { available: false, reasonKey: "models.reasonModelRemoved" };
    default:
      return { available: false, reasonKey: "models.reasonUnroutable" };
  }
}

// The vendor line above a card title: the catalogue's provider when the model
// resolved, otherwise the provider preset of the channels that declare it.
export function modelVendorLabel(item, facts) {
  const provider = String(facts?.provider || "").trim();
  if (provider) {
    return provider;
  }
  const channels = Array.isArray(item?.channels) ? item.channels : [];
  for (const channel of channels) {
    const preset = String(channel?.provider_preset || "").trim();
    if (preset) {
      return preset;
    }
  }
  return "";
}

// Wire-protocol names are not prose: they are drawn with the same labels the
// per-model connectivity test uses, so "chat_completions" reads identically in
// both places.
export function modelProtocolLabels(item) {
  const protocols = Array.isArray(item?.protocols) ? item.protocols : [];
  return protocols.map((protocol) => protocolLabel(protocol)).filter(Boolean);
}

function visibleCapabilities(facts) {
  if (!facts?.capabilities?.length) {
    return [];
  }
  return facts.capabilities.filter((capability) => !HIDDEN_CAPABILITIES.has(capability));
}

function capabilityChip(capability, t) {
  return CAPABILITY_LABELS[capability] ? t(CAPABILITY_LABELS[capability]) : capability;
}
