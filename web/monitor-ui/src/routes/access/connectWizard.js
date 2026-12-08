/*
 * The connect wizard's facts, in one React-free module so they can be tested.
 *
 * Three things live here and all three are easy to get subtly wrong:
 *
 *  1. The harness recipes. The base URL a harness needs is not always "the
 *     proxy with /v1": Claude Code wants the root (it appends /v1/messages
 *     itself), the OpenAI-compatible SDKs want /v1, and the proxy rejects
 *     `x-api-key` - every recipe therefore carries `Authorization: Bearer`.
 *  2. The verification requests. The verify step has to call real endpoints, so
 *     the endpoint set is a constant that the unit tests can pin: a change to
 *     the wizard cannot silently drop back to a client-side "everything ok".
 *  3. The outcomes. Each probe returns raw payloads; these pure functions turn
 *     them into pass/fail plus the i18n key that explains why, which is the part
 *     that must never invent a reason.
 */

// The exact endpoints the verification step calls. `VERIFICATION_REQUESTS`
// documents the method and path; `VERIFICATION_ENDPOINTS` is the flat form the
// component builds URLs from.
export const VERIFICATION_ENDPOINTS = {
  // The proxy entrypoint itself: an unauthenticated GET proves the listener
  // answers (a 401 is still an answer), and the same path lets the same-origin
  // case detect that the Monitor UI - not the proxy - is behind the URL.
  proxy: "/v1/models",
  authStatus: "/api/auth/status",
  authTokens: "/api/auth/tokens",
  modelSquare: "/api/model-square",
  channelSettings: "/api/settings/channels",
};

export const VERIFICATION_REQUESTS = [
  { id: "proxy", method: "GET", endpoint: VERIFICATION_ENDPOINTS.proxy, target: "proxy" },
  { id: "auth", method: "GET", endpoint: VERIFICATION_ENDPOINTS.authStatus, target: "monitor" },
  { id: "auth", method: "GET", endpoint: VERIFICATION_ENDPOINTS.authTokens, target: "monitor" },
  { id: "channels", method: "GET", endpoint: VERIFICATION_ENDPOINTS.modelSquare, target: "monitor" },
  { id: "channels", method: "GET", endpoint: VERIFICATION_ENDPOINTS.channelSettings, target: "monitor" },
];

export const VERIFICATION_CHECK_IDS = ["proxy", "auth", "channels"];

// `base` is the proxy origin the reader will actually point a client at. An
// empty or whitespace-only answer falls back to the page origin, because the
// wizard opens on the deployment the reader is already looking at.
export function normalizeBaseURL(value, fallback = "") {
  const raw = String(value ?? "").trim();
  if (!raw) {
    return String(fallback ?? "").replace(/\/+$/, "");
  }
  return raw.replace(/\/+$/, "");
}

export function isCrossOrigin(url, pageOrigin) {
  try {
    return new URL(url).origin !== new URL(pageOrigin).origin;
  } catch {
    // A typed address without a scheme or host is not something the browser can
    // fetch; treat it as cross-origin so the failure surfaces as "unreachable"
    // with the browser's own reason instead of a bogus same-origin check.
    return true;
  }
}

const TOKEN_VAR = "$TRAJECTA_TOKEN";

const curl = (path, body) =>
  `curl "$TRAJECTA_URL${path}" \\\n  -H "Authorization: Bearer $TRAJECTA_TOKEN" \\\n  -H "Content-Type: application/json" \\\n  -d '${body}'`;

/*
 * The harness catalog.
 *
 * `base` is the origin + path a client's base_url has to be set to; `env` lists
 * the environment variables that wire that client; `request` is one request the
 * harness is known to send, written against the same shell variables the env
 * block exports. The three routes are the proxy's documented entrypoints:
 * /v1/chat/completions, /v1/responses (Codex) and /v1/messages (Anthropic).
 */
export const HARNESS_RECIPES = [
  {
    id: "claude-code",
    labelKey: "connect.harness.claudeCode",
    hintKey: "connect.harness.claudeCodeHint",
    base: (origin) => origin,
    endpoint: "/v1/messages",
    env: (origin) => [
      ["ANTHROPIC_BASE_URL", origin],
      ["ANTHROPIC_AUTH_TOKEN", TOKEN_VAR],
    ],
    request: () =>
      curl(
        "/v1/messages",
        '{"model":"claude-sonnet-4-5","max_tokens":64,"messages":[{"role":"user","content":"ping"}]}',
      ),
  },
  {
    id: "codex",
    labelKey: "connect.harness.codex",
    hintKey: "connect.harness.codexHint",
    base: (origin) => `${origin}/v1`,
    endpoint: "/v1/responses",
    env: (origin) => [
      ["OPENAI_BASE_URL", `${origin}/v1`],
      ["OPENAI_API_KEY", TOKEN_VAR],
    ],
    request: () => curl("/v1/responses", '{"model":"gpt-5","input":"ping"}'),
  },
  {
    id: "openai-sdk",
    labelKey: "connect.harness.openaiSdk",
    hintKey: "connect.harness.openaiSdkHint",
    base: (origin) => `${origin}/v1`,
    endpoint: "/v1/chat/completions",
    env: (origin) => [
      ["OPENAI_BASE_URL", `${origin}/v1`],
      ["OPENAI_API_KEY", TOKEN_VAR],
    ],
    request: () =>
      `python - <<'PY'\nimport os\nfrom openai import OpenAI\n\nclient = OpenAI(base_url=os.environ["OPENAI_BASE_URL"], api_key=os.environ["OPENAI_API_KEY"])\nclient.chat.completions.create(model="gpt-5", messages=[{"role": "user", "content": "ping"}])\nPY`,
  },
  {
    id: "anthropic-sdk",
    labelKey: "connect.harness.anthropicSdk",
    hintKey: "connect.harness.anthropicSdkHint",
    base: (origin) => origin,
    endpoint: "/v1/messages",
    env: (origin) => [
      ["ANTHROPIC_BASE_URL", origin],
      ["ANTHROPIC_AUTH_TOKEN", TOKEN_VAR],
    ],
    request: () =>
      `python - <<'PY'\nimport os\nfrom anthropic import Anthropic\n\nclient = Anthropic(base_url=os.environ["ANTHROPIC_BASE_URL"], auth_token=os.environ["ANTHROPIC_AUTH_TOKEN"])\nclient.messages.create(model="claude-sonnet-4-5", max_tokens=64, messages=[{"role": "user", "content": "ping"}])\nPY`,
  },
  {
    id: "gemini",
    labelKey: "connect.harness.gemini",
    hintKey: "connect.harness.geminiHint",
    base: (origin) => origin,
    endpoint: "/v1beta/models/{model}:generateContent",
    env: (origin) => [["TRAJECTA_URL", origin]],
    request: () =>
      curl(
        "/v1beta/models/gemini-2.5-flash:generateContent",
        '{"contents":[{"role":"user","parts":[{"text":"ping"}]}]}',
      ),
  },
  {
    id: "custom",
    labelKey: "connect.harness.custom",
    hintKey: "connect.harness.customHint",
    base: (origin) => origin,
    endpoint: "/v1/chat/completions",
    env: () => [],
    request: () =>
      curl(
        "/v1/chat/completions",
        '{"model":"gpt-5","messages":[{"role":"user","content":"ping"}],"max_completion_tokens":64}',
      ),
  },
];

export function harnessRecipe(id) {
  return HARNESS_RECIPES.find((recipe) => recipe.id === id) || HARNESS_RECIPES[0];
}

export function harnessWhere(value) {
  return HARNESS_RECIPES.some((recipe) => recipe.id === value) ? value : HARNESS_RECIPES[0].id;
}

/** The base URL a recipe tells the reader to configure. */
export function recipeBaseURL(recipe, origin) {
  return recipe.base(normalizeBaseURL(origin, origin));
}

/**
 * The copyable environment block. `TRAJECTA_URL`/`TRAJECTA_TOKEN` are the names
 * docs/PROXY_USAGE_EXAMPLES.md uses, and the harness-specific lines are appended
 * so a reader can paste the whole block into one shell.
 */
export function recipeEnvBlock(recipe, origin) {
  // TRAJECTA_URL is the proxy *origin*, never the harness's base_url: the
  // request snippets below append the documented path (`/v1/...`, `/v1beta/...`)
  // to it, and a harness whose base_url already ends in /v1 (Codex, the OpenAI
  // SDK) would otherwise produce `/v1/v1/...`. The harness-specific variables
  // carry the base_url form that client wants.
  const root = normalizeBaseURL(origin, origin);
  const lines = [
    `export TRAJECTA_URL="${root}"`,
    `export TRAJECTA_TOKEN="sk-..."  # 在「API 令牌」页创建，只显示一次`,
  ];
  for (const [name, value] of recipe.env(root)) {
    // A harness line may point at the token rather than restate it: the raw
    // token appears exactly once in the block (the TRAJECTA_TOKEN export).
    lines.push(`export ${name}="${value === TOKEN_VAR ? "$TRAJECTA_TOKEN" : value}"`);
  }
  return lines.join("\n");
}

/**
 * The request snippet. Every command runs in the shell the env block just set,
 * so `$TRAJECTA_TOKEN` is already in scope and the token never has to be pasted
 * into the snippet itself.
 */
export function recipeRequest(recipe) {
  return recipe.request();
}

/* ------------------------------------------------------------------ outcomes */

const outcome = (ok, reasonKey, params = {}) => ({ ok, reasonKey, params });

/**
 * Proxy reachability.
 *
 * A same-origin request can be inspected: the proxy answers JSON (200 or the
 * documented 401 `invalid_api_key`), while the Monitor's SPA fallback answers
 * HTML - the exact mistake a reader makes by leaving the page origin in place.
 * A cross-origin request cannot be verified from this page at all: the Monitor
 * serves `connect-src 'self'`, so the browser refuses the request before it
 * leaves, and the rejection says nothing about the proxy. A genuine same-origin
 * failure (DNS, refused, mixed content) is carried through with its message.
 */
export function proxyProbeOutcome({ crossOrigin, status = 0, contentType = "", errorMessage = "" }) {
  if (errorMessage) {
    // A cross-origin rejection is a policy decision, not evidence about the
    // proxy: report it as "cannot verify here" and hand over the command that
    // can, rather than claiming the proxy is down.
    if (crossOrigin) {
      return { ...outcome(false, "connect.verify.proxyCrossOriginBlocked"), detail: errorMessage, unknown: true };
    }
    return { ...outcome(false, "connect.verify.proxyUnreachable"), detail: errorMessage };
  }
  if (crossOrigin) {
    return { ...outcome(true, "connect.verify.proxyReachable"), detail: "cross-origin" };
  }
  const type = String(contentType || "").toLowerCase();
  if (type.includes("application/json")) {
    return { ...outcome(true, "connect.verify.proxyOk"), detail: `HTTP ${status}` };
  }
  return { ...outcome(false, "connect.verify.notProxy"), detail: `HTTP ${status} ${type || "unknown content type"}` };
}

export function countActiveTokens(payload) {
  const items = Array.isArray(payload?.items) ? payload.items : [];
  return items.filter((item) => item && item.status === "active").length;
}

/**
 * Auth state. The Monitor can tell the wizard whether the deployment requires a
 * token (`/api/auth/status`) and whether the signed-in reader actually holds an
 * active one (`/api/auth/tokens`); "auth required but you have no token" is a
 * failure the wizard can name precisely instead of reporting a green check.
 */
export function authVerificationOutcome({ statusPayload, tokensPayload = null, errorMessage = "", sessionError = "" }) {
  if (errorMessage) {
    return { ...outcome(false, "connect.verify.authUnavailable"), detail: errorMessage };
  }
  if (!statusPayload) {
    return { ...outcome(false, "connect.verify.authUnavailable"), detail: "" };
  }
  if (statusPayload.auth_required === false) {
    return outcome(true, "connect.verify.authDisabled");
  }
  if (sessionError) {
    return { ...outcome(false, "connect.verify.authSessionFailed"), detail: sessionError };
  }
  const active = countActiveTokens(tokensPayload);
  if (active > 0) {
    return outcome(true, "connect.verify.authTokenOk", { count: active });
  }
  return outcome(false, "connect.verify.authNoToken");
}

/**
 * Channel availability. `summary.channels` counts the distinct enabled channels
 * that can actually serve a listed model right now - a model configured on a
 * disabled channel is not "available". When it is zero, the settings read
 * separates "nothing configured yet" from "configured but nothing is enabled".
 */
export function channelVerificationOutcome({ modelSquare = null, channelSettings = null, errorMessage = "" }) {
  if (errorMessage) {
    return { ...outcome(false, "connect.verify.channelsUnavailable"), detail: errorMessage };
  }
  const availableChannels = Number(modelSquare?.summary?.channels) || 0;
  const availableModels = Number(modelSquare?.summary?.available) || 0;
  if (availableChannels > 0) {
    return outcome(true, "connect.verify.channelsOk", { channels: availableChannels, models: availableModels });
  }
  if (channelSettings && channelSettings.initialized === false) {
    return outcome(false, "connect.verify.noChannelConfigured");
  }
  return outcome(false, "connect.verify.noAvailableChannel");
}

/** Whether every check has settled, and whether every one of them passed. */
export function verificationSummary(checks) {
  const entries = Object.values(checks || {});
  const settled = entries.every((check) => check.status === "pass" || check.status === "fail");
  // An unverifiable check ("the browser is not allowed to ask") is neither a
  // pass nor a failure, so it must not turn the summary red: the reader gets
  // the count and the command instead.
  const unknown = entries.filter((check) => check.status === "fail" && check.unknown).length;
  const failed = entries.filter((check) => check.status === "fail" && !check.unknown).length;
  return { settled, failed, unknown, allPassed: settled && failed === 0 && unknown === 0 };
}
