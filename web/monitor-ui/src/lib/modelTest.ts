import type { JSONPayload } from "./api";
/*
 * The per-model "quick connectivity test" is a read with a consequence: it asks
 * the backend to send one minimal request per declared protocol to the channel's
 * model endpoint and report what came back. This module is the part of that
 * feature that can be exercised without a browser or a network - the request
 * payload, the status -> tone/marker/label table, the chip projection and the
 * detection of the one actionable suggestion (turn Responses off for this
 * model).
 *
 * The status vocabulary comes from the API and is deliberately wider than
 * "ok/failed": a model that answers chat but 404s `/v1/responses` is neither.
 * A 404 without a provider error envelope is `unknown` rather than a failure:
 * the probe could not tell whether the endpoint or the model is missing.
 * Keeping the mapping here means the unit test can pin every value once instead
 * of a browser test having to click through twelve mocked upstream responses.
 */

/**
 * Every result status the endpoint can report. `MODEL_TEST_STATUS_META` must
 * cover all of them; `tests-unit/modelTest.test.js` walks this list.
 */
export const MODEL_TEST_STATUSES = [
  "ok",
  "invalid_response",
  "auth_failed",
  "model_not_found",
  "endpoint_not_supported",
  "unknown",
  "invalid_request",
  "rate_limited",
  "timeout",
  "network_error",
  "upstream_5xx",
  "skipped",
  "unsupported_protocol",
];

// `marker` is the non-colour signal the chip draws (`check`, `cross`, `skip`),
// so a reader who cannot tell the green and red fills apart still sees the
// outcome. `tone` is the chip's colour class; it never carries the meaning on
// its own.
const MODEL_TEST_STATUS_META = {
  ok: { tone: "green", marker: "check", labelKey: "channelDetail.testStatusOk" },
  invalid_response: { tone: "danger", marker: "cross", labelKey: "channelDetail.testStatusInvalidResponse" },
  auth_failed: { tone: "danger", marker: "cross", labelKey: "channelDetail.testStatusAuthFailed" },
  model_not_found: { tone: "danger", marker: "cross", labelKey: "channelDetail.testStatusModelNotFound" },
  endpoint_not_supported: { tone: "danger", marker: "cross", labelKey: "channelDetail.testStatusEndpointMissing" },
  unknown: { tone: "default", marker: "skip", labelKey: "channelDetail.testStatusUnknown" },
  invalid_request: { tone: "danger", marker: "cross", labelKey: "channelDetail.testStatusInvalidRequest" },
  rate_limited: { tone: "gold", marker: "cross", labelKey: "channelDetail.testStatusRateLimited" },
  timeout: { tone: "gold", marker: "cross", labelKey: "channelDetail.testStatusTimeout" },
  network_error: { tone: "gold", marker: "cross", labelKey: "channelDetail.testStatusNetworkError" },
  upstream_5xx: { tone: "danger", marker: "cross", labelKey: "channelDetail.testStatusUpstreamError" },
  skipped: { tone: "default", marker: "skip", labelKey: "channelDetail.testStatusSkipped" },
  unsupported_protocol: { tone: "default", marker: "skip", labelKey: "channelDetail.testStatusUnsupportedProtocol" },
};

const FALLBACK_STATUS_META = { tone: "default", marker: "cross", labelKey: null };

const SUMMARY_META = {
  ok: { tone: "green", labelKey: "channelDetail.testSummaryOk" },
  partial: { tone: "gold", labelKey: "channelDetail.testSummaryPartial" },
  failed: { tone: "danger", labelKey: "channelDetail.testSummaryFailed" },
  inconclusive: { tone: "default", labelKey: "channelDetail.testSummaryInconclusive" },
  unsupported: { tone: "default", labelKey: "channelDetail.testSummaryUnsupported" },
};

// Protocol names are wire names, not prose: "Chat Completions" is what the
// provider's own documentation calls it in every language. Unknown additions
// (a future protocol) fall back to the underscored name with a space.
const PROTOCOL_LABELS = {
  chat_completions: "Chat Completions",
  responses: "Responses",
  completions: "Completions",
  messages: "Messages",
  embeddings: "Embeddings",
  models: "Models",
  tokenize: "Tokenize",
};

/**
 * The request body. `protocol: "auto"` lets the backend probe every protocol the
 * channel declares; the UI does not pick one. The API key never travels here -
 * the channel already holds it - and the unit test pins that.
 *
 * @param {{channelID?: string, model?: string, protocol?: string}} input
 * @returns {{channel_id: string, model: string, protocol: string}}
 */
export function buildModelTestPayload({ channelID = "", model = "", protocol = "auto" } = {}) {
  return {
    channel_id: String(channelID || ""),
    model: String(model || ""),
    protocol: protocol || "auto",
  };
}

/**
 * The status -> presentation table, with a defensive fallback so a backend that
 * grows a status before the UI does still renders the raw value rather than
 * nothing.
 *
 * @param {string} status
 * @returns {{tone: string, marker: "check"|"cross"|"skip", labelKey: string|null}}
 */
export function modelTestStatusMeta(status: JSONPayload) {
  const key = String(status || "")
    .trim()
    .toLowerCase();
  return (MODEL_TEST_STATUS_META as Record<string, JSONPayload>)[key] || FALLBACK_STATUS_META;
}

export function modelTestStatusTone(status: JSONPayload) {
  return modelTestStatusMeta(status).tone;
}

export function modelTestStatusMarker(status: JSONPayload) {
  return modelTestStatusMeta(status).marker;
}

export function modelTestStatusLabelKey(status: JSONPayload) {
  return modelTestStatusMeta(status).labelKey;
}

/**
 * A protocol's display name. `protocolLabel("chat_completions")` is the string
 * the chip prints after its marker.
 */
export function protocolLabel(protocol: JSONPayload) {
  const key = String(protocol || "")
    .trim()
    .toLowerCase();
  const labels: Record<string, string> = PROTOCOL_LABELS;
  if (labels[key]) {
    return labels[key];
  }
  if (!key) {
    return "";
  }
  return key.replaceAll("_", " ");
}

/**
 * Latency text for a chip or the block header. Sub-second probes are the common
 * case and their milliseconds are the number an operator compares, so they stay
 * in ms; a slow one switches to seconds so the chip does not grow an unreadable
 * five digits. The unit itself comes from the dictionary (`t`), which is why
 * this takes a translator rather than hardcoding "ms": the Chinese console says
 * 毫秒. `t` is the only argument beyond the number, so the mapping is still
 * testable without a browser.
 *
 * @param t the page translator
 * @param {unknown} value
 */
export function testLatencyText(t: JSONPayload, value: JSONPayload) {
  // `Number(null)` and `Number("")` are both 0, which would print "0 ms" for a
  // latency the payload does not carry at all.
  if (value === null || value === undefined || value === "") {
    return "";
  }
  const ms = Number(value);
  if (!Number.isFinite(ms) || ms < 0) {
    return "";
  }
  if (ms < 1000) {
    return t("channelDetail.testLatency", { ms: Math.round(ms) });
  }
  return t("channelDetail.testLatencySeconds", { seconds: (ms / 1000).toFixed(1) });
}

function chipTitle(entry: JSONPayload) {
  return [entry.method, entry.path, entry.error, entry.hint]
    .filter((part) => part !== "" && part !== undefined && part !== null)
    .join(" · ");
}

/**
 * One entry per probed protocol, already reduced to what the chip renders. The
 * component owns the translation call, so this stays usable under `node --test`.
 *
 * @param result the POST /api/provider-model-test 200 payload
 */
export function modelTestChips(result: JSONPayload = {}) {
  const entries = Array.isArray(result?.results) ? result.results : [];
  return entries.map((entry: JSONPayload) => {
    const status = String(entry?.status || "");
    const meta = modelTestStatusMeta(status);
    const rawLatency = entry?.latency_ms === null || entry?.latency_ms === undefined ? NaN : Number(entry.latency_ms);
    return {
      protocol: String(entry?.protocol || ""),
      label: protocolLabel(entry?.protocol),
      status,
      tone: meta.tone,
      marker: meta.marker,
      labelKey: meta.labelKey,
      latencyMs: Number.isFinite(rawLatency) && rawLatency >= 0 ? rawLatency : null,
      httpStatus: entry?.http_status ?? null,
      error: entry?.error || "",
      hint: entry?.hint || "",
      title: chipTitle(entry || {}),
    };
  });
}

/**
 * The block header: does the model work at all, and over which protocols. The
 * summary tone and label come from the report status, except that an
 * all-inconclusive report is always neutral: current backends report it as
 * `inconclusive`, and a legacy `failed` report with no failed chip (every tried
 * protocol `unknown`) gets the same neutral treatment. The chips carry the
 * per-protocol detail; `ok`, `failed` and `skipped` are derived from the chip
 * markers.
 *
 * `failed` is exactly the chips with the `cross` marker. `unknown` is not a
 * definite failure, so it shares the non-failure `skipped` bucket with the
 * protocols that were skipped or unsupported for this model.
 *
 * @param result
 */
export function summarizeModelTest(result: JSONPayload = {}) {
  const chips = modelTestChips(result);
  const ok = chips.filter((chip: JSONPayload) => chip.marker === "check").length;
  // `skip` covers skipped, unsupported_protocol and the inconclusive unknown.
  const skipped = chips.filter((chip: JSONPayload) => chip.marker === "skip").length;
  const failed = chips.filter((chip: JSONPayload) => chip.marker === "cross").length;
  const status = String(result?.status || "");
  let summary: JSONPayload = (SUMMARY_META as Record<string, JSONPayload>)[status] || { tone: "default", labelKey: null };
  // v3.7.9-era backends answered `failed` for an all-unknown report; keep that
  // payload neutral too when no chip is a definite failure (and nothing worked).
  if (status === "failed" && failed === 0 && ok === 0 && chips.length > 0) {
    summary = SUMMARY_META.inconclusive;
  }
  return {
    status,
    tone: summary.tone,
    summaryLabelKey: summary.labelKey,
    chips,
    total: chips.length,
    ok,
    failed,
    skipped,
    durationMs: Number.isFinite(Number(result?.duration_ms)) ? Number(result.duration_ms) : null,
  };
}

/**
 * The only suggestion the UI can act on, and only for the incident shape: chat
 * answers, `/v1/responses` does not, so the channel's declared Responses support
 * is wrong for this model. `null` when nothing is actionable.
 *
 * @param result
 * @returns {{kind: string, capability: string, scope: string, message?: string}|null}
 */
export function disableResponsesSuggestion(result: JSONPayload = {}) {
  const suggestions = Array.isArray(result?.suggestions) ? result.suggestions : [];
  return (
    suggestions.find(
      (suggestion: JSONPayload) =>
        suggestion?.kind === "disable_capability" && suggestion?.capability === "responses" && suggestion?.scope === "model",
    ) || null
  );
}

/** The PATCH body for the suggestion action. */
export function disableResponsesPayload() {
  return { supports_responses: false };
}

/**
 * The local echo of a successful "disable Responses" write. The probe that
 * produced the result cannot be re-run for free, so the result keeps the
 * observation but drops the action: the suggestion is applied, the declared map
 * no longer claims Responses, and the block says so.
 *
 * @param result
 */
export function applyResponsesDisabled(result: JSONPayload = {}) {
  const declared = { ...(result?.declared || {}), responses: false };
  const suggestions = Array.isArray(result?.suggestions)
    ? result.suggestions.filter(
        (suggestion: JSONPayload) =>
          !(suggestion?.kind === "disable_capability" && suggestion?.capability === "responses" && suggestion?.scope === "model"),
      )
    : [];
  return { ...result, declared, suggestions, responses_disabled: true };
}
