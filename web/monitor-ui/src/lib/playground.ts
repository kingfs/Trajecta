/*
 * Pure helpers for the Browser Playground (#13b): protocol list, response text
 * extraction for the three wire families, and the SSE block parser. Kept free
 * of React/DOM so node unit tests can pin the wire rules.
 */

export const PLAYGROUND_PROTOCOLS = ["chat_completions", "responses", "anthropic_messages"] as const;
export type PlaygroundProtocol = (typeof PLAYGROUND_PROTOCOLS)[number];

export type PlaygroundMaskingRule = {
  rule?: string;
  vendor?: string;
  kind?: string;
  count: number;
};

export type PlaygroundSecretMasking = {
  triggered: boolean;
  count: number;
  rules: PlaygroundMaskingRule[];
};

export type PlaygroundUsage = {
  input_tokens?: number;
  output_tokens?: number;
  total_tokens?: number;
  reasoning_tokens?: number;
  cache_read_tokens?: number;
  cache_creation_tokens?: number;
};

export type PlaygroundMetadata = {
  trace_id?: string;
  selected_upstream_id?: string;
  duration_ms?: number;
  ttft_ms?: number;
  usage?: PlaygroundUsage;
  secret_masking?: PlaygroundSecretMasking;
  trace_error?: string;
  /** Stream metadata only: whether the upstream response status was 2xx. */
  ok?: boolean;
  /** Stream metadata only: the upstream response status. */
  status?: number;
  /** Optional error message an SSE metadata frame carries. */
  error?: string;
};

export type PlaygroundEnvelope = PlaygroundMetadata & {
  ok?: boolean;
  status?: number;
  protocol?: string;
  stream?: boolean;
  response?: unknown;
  error?: string;
};

type UnknownRecord = Record<string, unknown>;

function asRecord(value: unknown): UnknownRecord | null {
  return value && typeof value === "object" && !Array.isArray(value) ? (value as UnknownRecord) : null;
}

function textFromContentPart(part: unknown): string {
  if (typeof part === "string") {
    return part;
  }
  const record = asRecord(part);
  if (!record) {
    return "";
  }
  for (const key of ["text", "input_text", "output_text", "content", "refusal"]) {
    const value = record[key];
    if (typeof value === "string") {
      return value;
    }
  }
  return "";
}

function textFromContent(content: unknown): string {
  if (typeof content === "string") {
    return content;
  }
  if (!Array.isArray(content)) {
    return "";
  }
  return content.map(textFromContentPart).join("");
}

/**
 * Extract the assistant-visible text from a non-streaming response of one of
 * the three protocol families. Unknown shapes yield an empty string rather
 * than throwing; the raw response is still shown by the page.
 */
export function extractPlaygroundText(response: unknown, protocol: PlaygroundProtocol): string {
  if (typeof response === "string") {
    return response;
  }
  const record = asRecord(response);
  if (!record) {
    return "";
  }
  if (protocol === "chat_completions") {
    const choices = Array.isArray(record.choices) ? record.choices : [];
    const first = asRecord(choices[0]);
    const message = asRecord(first?.message);
    if (message) {
      const content = textFromContent(message.content);
      if (content) {
        return content;
      }
      if (typeof message.refusal === "string" && message.refusal) {
        return message.refusal;
      }
    }
    if (typeof first?.text === "string") {
      return first.text;
    }
    return "";
  }
  if (protocol === "anthropic_messages") {
    const content = textFromContent(record.content);
    if (content) {
      return content;
    }
    return typeof record.completion === "string" ? record.completion : "";
  }
  // responses
  if (typeof record.output_text === "string" && record.output_text) {
    return record.output_text;
  }
  const output = Array.isArray(record.output) ? record.output : [];
  const parts: string[] = [];
  for (const item of output) {
    const entry = asRecord(item);
    // Only assistant message items are user-visible output. Reasoning items
    // also carry a `content` array (reasoning_text) in local Responses mode.
    if (entry?.type !== "message") {
      continue;
    }
    const content = textFromContent(entry.content);
    if (content) {
      parts.push(content);
    }
  }
  return parts.join("");
}

function streamDeltaText(record: UnknownRecord, protocol: PlaygroundProtocol): string {
  if (protocol === "chat_completions") {
    const choices = Array.isArray(record.choices) ? record.choices : [];
    const first = asRecord(choices[0]);
    const delta = asRecord(first?.delta);
    if (delta) {
      const content = textFromContent(delta.content);
      if (content) {
        return content;
      }
      if (typeof delta.refusal === "string" && delta.refusal) {
        return delta.refusal;
      }
    }
    return typeof first?.text === "string" ? first.text : "";
  }
  if (protocol === "anthropic_messages") {
    const type = typeof record.type === "string" ? record.type : "";
    if (type === "content_block_delta") {
      const delta = asRecord(record.delta);
      return typeof delta?.text === "string" ? delta.text : "";
    }
    if (type === "content_block_start") {
      const block = asRecord(record.content_block);
      return typeof block?.text === "string" ? block.text : "";
    }
    return "";
  }
  // responses
  const type = typeof record.type === "string" ? record.type : "";
  if (type === "response.output_text.delta" || type.endsWith(".output_text.delta")) {
    return typeof record.delta === "string" ? record.delta : "";
  }
  if (type === "response.refusal.delta" && typeof record.delta === "string") {
    return record.delta;
  }
  if (typeof record.delta === "string" && type.endsWith(".delta") && !type.includes("reasoning")) {
    return record.delta;
  }
  return "";
}

export type PlaygroundSSEBlockResult = {
  text: string;
  metadata?: PlaygroundMetadata;
  error?: string;
  done: boolean;
};

function errorMessageFrom(value: unknown, depth = 0): string {
  if (depth > 4) {
    return "";
  }
  if (typeof value === "string") {
    return value.trim();
  }
  const record = asRecord(value);
  if (!record) {
    return "";
  }
  for (const key of ["message", "error", "response", "detail"]) {
    const field = record[key];
    if (typeof field === "string" && field.trim()) {
      return field.trim();
    }
    const nested = errorMessageFrom(field, depth + 1);
    if (nested) {
      return nested;
    }
  }
  return "";
}

function streamErrorMessage(record: UnknownRecord, eventName: string): string {
  const type = typeof record.type === "string" ? record.type : "";
  const failed = eventName === "error" || eventName === "response.failed" || type === "error" || type === "response.failed";
  if (failed) {
    return errorMessageFrom(record);
  }
  if (record.error !== undefined && record.error !== null) {
    const message = errorMessageFrom(record.error);
    if (message) {
      return message;
    }
  }
  const response = asRecord(record.response);
  if (response && response.error !== undefined && response.error !== null) {
    return errorMessageFrom(response.error);
  }
  return "";
}

/**
 * Parse one SSE block (the text between blank lines) emitted by the proxy.
 * `playground.meta` is the trailing metadata event; every other `data:` line
 * is a protocol chunk whose text delta is extracted for `protocol`.
 */
export function parsePlaygroundSSEBlock(block: string, protocol: PlaygroundProtocol): PlaygroundSSEBlockResult {
  let eventName = "";
  const dataLines: string[] = [];
  for (const rawLine of block.split("\n")) {
    const line = rawLine.endsWith("\r") ? rawLine.slice(0, -1) : rawLine;
    if (line.startsWith("event:")) {
      eventName = line.slice("event:".length).trim();
    } else if (line.startsWith("data:")) {
      dataLines.push(line.slice("data:".length).trimStart());
    }
  }
  if (dataLines.length === 0) {
    return { text: "", done: false };
  }
  const data = dataLines.join("\n").trim();
  if (!data) {
    return { text: "", done: false };
  }
  if (eventName === "playground.meta") {
    try {
      const metadata = JSON.parse(data) as PlaygroundMetadata;
      return { text: "", metadata, done: true };
    } catch {
      return { text: "", done: false };
    }
  }
  if (data === "[DONE]") {
    return { text: "", done: true };
  }
  let parsed: unknown;
  try {
    parsed = JSON.parse(data);
  } catch {
    if (eventName === "error" || eventName === "response.failed") {
      return { text: "", done: eventName === "response.failed", error: data.trim() };
    }
    return { text: "", done: false };
  }
  const record = asRecord(parsed);
  if (!record) {
    return { text: "", done: false };
  }
  const error = streamErrorMessage(record, eventName);
  if (error) {
    const type = typeof record.type === "string" ? record.type : "";
    return {
      text: "",
      done: type === "response.failed" || type === "error" || eventName === "response.failed",
      error,
    };
  }
  return { text: streamDeltaText(record, protocol), done: false };
}

/**
 * Chunk-safe SSE accumulator. Network chunks may split CRLF pairs (or even a
 * multi-byte character) at any boundary, so line endings are normalized on the
 * accumulated stream rather than per chunk: a trailing `\r` waits for the next
 * chunk instead of becoming a separate blank line.
 */
export type PlaygroundSSEAccumulator = {
  buffer: string;
  pendingCR: boolean;
};

export function createPlaygroundSSEAccumulator(): PlaygroundSSEAccumulator {
  return { buffer: "", pendingCR: false };
}

function drainPlaygroundSSEBlocks(accumulator: PlaygroundSSEAccumulator, protocol: PlaygroundProtocol): PlaygroundSSEBlockResult[] {
  const results: PlaygroundSSEBlockResult[] = [];
  let boundary = accumulator.buffer.indexOf("\n\n");
  while (boundary >= 0) {
    const block = accumulator.buffer.slice(0, boundary);
    accumulator.buffer = accumulator.buffer.slice(boundary + 2);
    if (block.trim()) {
      results.push(parsePlaygroundSSEBlock(block, protocol));
    }
    boundary = accumulator.buffer.indexOf("\n\n");
  }
  return results;
}

export function pushPlaygroundSSEChunk(
  accumulator: PlaygroundSSEAccumulator,
  chunk: string,
  protocol: PlaygroundProtocol,
): PlaygroundSSEBlockResult[] {
  let raw = chunk;
  if (accumulator.pendingCR) {
    raw = `\r${raw}`;
    accumulator.pendingCR = false;
  }
  if (raw.endsWith("\r")) {
    accumulator.pendingCR = true;
    raw = raw.slice(0, -1);
  }
  accumulator.buffer += raw.replace(/\r\n/g, "\n").replace(/\r/g, "\n");
  return drainPlaygroundSSEBlocks(accumulator, protocol);
}

export function finishPlaygroundSSE(accumulator: PlaygroundSSEAccumulator, protocol: PlaygroundProtocol): PlaygroundSSEBlockResult[] {
  if (accumulator.pendingCR) {
    accumulator.buffer += "\n";
    accumulator.pendingCR = false;
  }
  const results = drainPlaygroundSSEBlocks(accumulator, protocol);
  if (accumulator.buffer.trim()) {
    const block = accumulator.buffer;
    accumulator.buffer = "";
    results.push(parsePlaygroundSSEBlock(block, protocol));
  } else {
    accumulator.buffer = "";
  }
  return results;
}

/** Normalize an optional max-tokens form value into the API field (0 = omitted). */
export function parsePlaygroundMaxTokens(raw: string): number {
  const trimmed = raw.trim();
  if (!trimmed) {
    return 0;
  }
  const value = Number(trimmed);
  if (!Number.isFinite(value) || !Number.isInteger(value)) {
    return 0;
  }
  return value;
}
