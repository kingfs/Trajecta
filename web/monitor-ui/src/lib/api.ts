/**
 * Query parameters accepted by `apiURL`: `URLSearchParams` passes through, a
 * plain object covers the string/number/boolean flags the pages build.
 */
import { ApiError, apiErrorFromResponse } from "./api/errors.ts";

export type QueryParams = Record<string, string | number | boolean | null | undefined> | URLSearchParams | null;

/** Options accepted by the low-level JSON request helpers. */
export type JSONRequestOptions = {
  method?: string;
  headers?: Record<string, string>;
  body?: BodyInit | null;
  signal?: AbortSignal;
};

/**
 * The Monitor's JSON wire is dynamic at this single boundary: the shape is
 * decided by the endpoint, and callers pass the payload to their own typed
 * views (often through a zod schema in `hooks/useJSON`). `unknown` here would
 * force an assertion at every call site before that typed boundary; `any` is
 * confined to this alias so the migration does not change runtime behaviour.
 */
// biome-ignore lint/suspicious/noExplicitAny: documented dynamic JSON boundary.
export type JSONPayload = any;

/** A path segment may be absent; stringify before encoding (the legacy behaviour). */
const encodePathPart = (value: string | number | boolean | undefined): string => encodeURIComponent(String(value));

export const apiPaths = {
  authStatus: "/api/auth/status",
  authCheck: "/api/auth/check",
  authLogin: "/api/auth/login",
  authLogout: "/api/auth/logout",
  authMe: "/api/auth/me",
  authPassword: "/api/auth/password",
  authTokens: "/api/auth/tokens",
  overview: "/api/overview",
  // API usage quality statistics (#121): read-only aggregation of the request
  // index by endpoint, model or provider over the selected window.
  usageEndpoints: "/api/usage/endpoints",
  usageModels: "/api/usage/models",
  usageProviders: "/api/usage/providers",
  onboarding: "/api/onboarding",
  // Browser Playground (#13b): one POST runs a synthesized request through the
  // in-process proxy handler and answers with output + trace metadata.
  playgroundRun: "/api/playground/run",
  // The build identity and the About page's two switches. Readable by every
  // signed-in role, unlike the /api/system/* reads below.
  about: "/api/about",
  versionLatest: "/api/version/latest",
  systemRuntime: "/api/system/runtime",
  systemHost: "/api/system/host",
  systemDatabase: "/api/system/db",
  systemSlowQueries: "/api/system/slow-queries",
  // Admin-only read of the append-only management-operation audit log behind
  // the System page's Operation Audit tab. Query params are built by
  // lib/operationAudits; nothing on the page writes or deletes a row.
  operationAudits: "/api/operation-audits",
  events: "/api/events",
  eventsSummary: "/api/events/summary",
  eventsSocket: "/api/events/ws",
  eventsReadAll: "/api/events/read-all",
  eventRead: (eventID: string | number | boolean | undefined) => `/api/events/${encodePathPart(eventID)}/read`,
  eventResolve: (eventID: string | number | boolean | undefined) => `/api/events/${encodePathPart(eventID)}/resolve`,
  eventIgnore: (eventID: string | number | boolean | undefined) => `/api/events/${encodePathPart(eventID)}/ignore`,
  traces: "/api/traces",
  // Distinct filterable values that appeared in the selected traffic window.
  // A live collection read, not a snapshot: see REALTIME_LIVE_SUBPATHS in
  // lib/realtime.ts.
  traceFilterOptions: "/api/traces/filter-options",
  findings: "/api/findings",
  // The credential-masking audit table. It is the only read that returns the
  // masked value next to the stand-in that replaced it; the event feed
  // deliberately carries neither.
  secretMasks: "/api/secret-masks",
  // The global real-to-stand-in mapping file. Separate from the per-trace audit
  // above: these pairs are not tied to one recording, and a row can be deleted
  // while the proxy runs.
  secretMappings: "/api/secret-mappings",
  secretMapping: (seq: string | number | boolean | undefined) => `/api/secret-mappings/${encodePathPart(seq)}`,
  // The false-positive list consulted before a replacement is rendered. Unlike
  // a mapping delete, an entry here stops the rule from masking the value.
  secretSuppressions: "/api/secret-suppressions",
  secretSuppression: (id: string | number | boolean | undefined) => `/api/secret-suppressions/${encodePathPart(id)}`,
  responsesAuditTrace: "/api/responses/audit/trace",
  responsesFunctionExecutors: "/api/responses/function-executors",
  analysis: "/api/analysis",
  analysisJobs: "/api/analysis/jobs",
  analysisBatchReanalyze: "/api/analysis/batch/reanalyze",
  trace: (traceID: string | number | boolean | undefined) => `/api/traces/${encodePathPart(traceID)}`,
  traceRaw: (traceID: string | number | boolean | undefined) => `/api/traces/${encodePathPart(traceID)}/raw`,
  traceObservation: (traceID: string | number | boolean | undefined) => `/api/traces/${encodePathPart(traceID)}/observation`,
  traceFindings: (traceID: string | number | boolean | undefined) => `/api/traces/${encodePathPart(traceID)}/findings`,
  traceResources: (traceID: string | number | boolean | undefined) => `/api/traces/${encodePathPart(traceID)}/resources`,
  traceResourceLocate: (traceID: string | number | boolean | undefined) => `/api/traces/${encodePathPart(traceID)}/resources/locate`,
  traceFindingLocate: (traceID: string | number, findingID: string | number | boolean | undefined) =>
    `/api/traces/${encodePathPart(traceID)}/findings/${encodePathPart(findingID)}/locate`,
  traceMaskLocate: (traceID: string | number, maskID: string | number | boolean | undefined) =>
    `/api/traces/${encodePathPart(traceID)}/secret-masks/${encodePathPart(maskID)}/locate`,
  tracePerformance: (traceID: string | number | boolean | undefined) => `/api/traces/${encodePathPart(traceID)}/performance`,
  traceDownload: (traceID: string | number | boolean | undefined) => `/api/traces/${encodePathPart(traceID)}/download`,
  traceRepairUsage: (traceID: string | number | boolean | undefined) => `/api/traces/${encodePathPart(traceID)}/repair-usage`,
  traceReparse: (traceID: string | number | boolean | undefined) => `/api/traces/${encodePathPart(traceID)}/reparse`,
  traceReanalyze: (traceID: string | number | boolean | undefined) => `/api/traces/${encodePathPart(traceID)}/reanalyze`,
  sessions: "/api/sessions",
  // One row per project directory a harness declared in its prompt, with the
  // sessions attributed to it. `project` on /api/sessions filters by root_key.
  projects: "/api/projects",
  projectsBackfill: "/api/projects/backfill",
  // Detection health: declared vs rejected declarations, why they were
  // rejected, and which harness they came from. The drift alarm.
  projectsDetection: "/api/projects/detection",
  // Operator merges: one raw path counted as another project. Read-time only.
  projectAliases: "/api/project-aliases",
  session: (sessionID: string | number | boolean | undefined) => `/api/sessions/${encodePathPart(sessionID)}`,
  // The trajectory endpoint caps the default view (about 500 traces) and can
  // stream the complete session as NDJSON instead of buffering it.
  sessionTrajectory: (sessionID: string | number, { full = false, stream = false }: { full?: boolean; stream?: boolean } = {}) => {
    const params = new URLSearchParams();
    if (full) params.set("full", "1");
    if (stream) params.set("stream", "1");
    const query = params.toString();
    return `/api/sessions/${encodePathPart(sessionID)}/trajectory${query ? `?${query}` : ""}`;
  },
  // The step model behind the trace page's 轨迹 and 统计 tabs. It is derived on
  // demand from the index rows plus the cassettes; nothing is persisted, so the
  // only parameter that matters is how many steps the window returns.
  traceSessionSteps: (
    traceID: string | number,
    { limit = 0, before = "", after = "", section = "" }: { limit?: number; before?: string; after?: string; section?: string } = {},
  ) => {
    const params = new URLSearchParams();
    if (limit > 0) params.set("limit", String(limit));
    if (before) params.set("before", before);
    if (after) params.set("after", after);
    if (section) params.set("section", section);
    const query = params.toString();
    return `/api/traces/${encodePathPart(traceID)}/session-steps${query ? `?${query}` : ""}`;
  },
  sessionSteps: (
    sessionID: string | number,
    { limit = 0, before = "", after = "", section = "" }: { limit?: number; before?: string; after?: string; section?: string } = {},
  ) => {
    const params = new URLSearchParams();
    if (limit > 0) params.set("limit", String(limit));
    if (before) params.set("before", before);
    if (after) params.set("after", after);
    if (section) params.set("section", section);
    const query = params.toString();
    return `/api/sessions/${encodePathPart(sessionID)}/steps${query ? `?${query}` : ""}`;
  },
  sessionReanalyze: (sessionID: string | number | boolean | undefined) => `/api/sessions/${encodePathPart(sessionID)}/reanalyze`,
  models: "/api/models",
  // The configuration-facing catalogue: every model an enabled channel
  // exposes. /api/models above remains the traffic-facing list.
  modelSquare: "/api/model-square",
  model: (model: string | number | boolean | undefined) => `/api/models/${encodePathPart(model)}`,
  modelSpecLookup: (model: string | number | boolean | undefined) => `/api/models/${encodePathPart(model)}/spec-lookup`,
  providers: "/api/channels",
  provider: (providerID: string | number | boolean | undefined) => `/api/channels/${encodePathPart(providerID)}`,
  providerProbe: (providerID: string | number | boolean | undefined) => `/api/channels/${encodePathPart(providerID)}/probe`,
  providerModels: (providerID: string | number | boolean | undefined) => `/api/channels/${encodePathPart(providerID)}/models`,
  providerModelsBatch: (providerID: string | number | boolean | undefined) => `/api/channels/${encodePathPart(providerID)}/models/batch`,
  providerModel: (providerID: string | number, model: string | number | boolean | undefined) =>
    `/api/channels/${encodePathPart(providerID)}/models/${encodePathPart(model)}`,
  // The channel API-key pool: the primary key is synthesized as "default" and
  // is edited through the channel's api_key field; this collection manages the
  // additional keys and their rotation order.
  providerCredentials: (providerID: string | number | boolean | undefined) => `/api/channels/${encodePathPart(providerID)}/credentials`,
  providerCredential: (providerID: string | number | boolean | undefined, credentialID: string | number | boolean | undefined) =>
    `/api/channels/${encodePathPart(providerID)}/credentials/${encodePathPart(credentialID)}`,
  providerCredentialOrder: (providerID: string | number | boolean | undefined) =>
    `/api/channels/${encodePathPart(providerID)}/credentials/order`,
  // The per-model quick connectivity test: one POST probes every protocol the
  // channel declares for the given model and returns the per-protocol outcome.
  providerModelTest: "/api/provider-model-test",
  // Interface auto-detection: probes the model's protocol surfaces and writes
  // the ``channel_models`` supports_* columns. With only ``channel_id`` it
  // detects every enabled model of that channel.
  providerModelDetect: "/api/provider-model-detect",
  providerProbePreview: "/api/provider-probe",
  providerProbeReport: "/api/provider-probe/report",
  providerProbeApply: "/api/provider-probe/report/apply",
  providerPresets: "/api/provider-presets",
  providerCatalog: "/api/catalog/providers",
  // Channel plugins: the vendor catalog units gated by the plugins page.
  plugins: "/api/plugins",
  plugin: (pluginID: string | number | boolean | undefined) => `/api/plugins/${encodePathPart(pluginID)}`,
  // Detection plugins: the algorithm catalog behind the plugins page's
  // detection tab. Same enablement pattern as the channel plugins above; the
  // PATCH also carries opaque per-plugin settings and answers 409
  // plugin_in_use when a hot-lane plugin still has stand-in mappings.
  detectorPlugins: "/api/detector-plugins",
  detectorPlugin: (pluginID: string | number | boolean | undefined) => `/api/detector-plugins/${encodePathPart(pluginID)}`,
  // Detection observability: hot-path counters, the 30-day per-rule replacement
  // tally and the suppression/mapping sizes behind the detection tab's stats
  // section. Admin-only read.
  detectorPluginStats: "/api/detector-plugins/stats",
  // The read-only rule sandbox: POST a body, get every finding's rule, span,
  // confidence, suppression decision and a format-preserving stand-in rendered
  // by a throwaway in-memory vault. It never writes the durable mapping store.
  detectorPluginSecretmaskTest: "/api/detector-plugins/secretmask/test",
  // The static logical structure of the Exchange IR behind 质量 → XIR 结构.
  // Metadata only: no traffic and no store reads; the plugin overlay comes
  // from the detector-plugins catalog above.
  xirStructure: "/api/xir/structure",
  routingInspect: "/api/routing/inspect",
  routingSettings: "/api/settings/routing",
  networkProxySettings: "/api/settings/network-proxy",
  // The two parse lanes (fresh traffic and the historical sweep) and their live
  // depth. The reset only clears the sweep's cursor; it writes no derived data.
  settingsAnalysisQueue: "/api/settings/analysis-queue",
  analysisQueueResetBackfill: "/api/settings/analysis-queue/reset-backfill",
  ratesAlertsSettings: "/api/settings/rates-alerts",
  modelAliases: "/api/model-aliases",
  modelAliasValidate: "/api/model-aliases/validate",
  modelAlias: (aliasID: string | number | boolean | undefined) => `/api/model-aliases/${encodePathPart(aliasID)}`,
  upstream: (upstreamID: string | number | boolean | undefined) => `/api/upstreams/${encodePathPart(upstreamID)}`,
};

// Discard the pre-cookie credential without ever reading or reusing it. Storage
// may be unavailable in private/restricted contexts; that must not block login.
export function clearLegacyMonitorToken() {
  try {
    window.localStorage.removeItem("trajecta.monitor.token");
  } catch {
    // The cookie session does not depend on browser-readable storage.
  }
}

export async function loginMonitor(credentials: Record<string, unknown>): Promise<JSONPayload> {
  await postJSON(apiPaths.authLogin, credentials);
  // A successful password check is not proof that the browser accepted the
  // cookie. Do not enter the app (or invent an admin role) until it authenticates.
  try {
    return await requestJSON(apiPaths.authMe);
  } catch (error) {
    // A server accepted the password but the follow-up request arrived without
    // that session cookie. Keep this distinct from bad credentials so the sign-in
    // screen can explain the browser-side problem instead of blaming the password.
    if (error instanceof ApiError && (error.status === 401 || error.status === 403)) {
      throw new ApiError("browser did not keep the session cookie", {
        status: error.status,
        code: "session_not_established",
        details: error.details,
        payload: error.payload,
      });
    }
    throw error;
  }
}

export function logoutMonitor() {
  // The HttpOnly cookie can only be cleared by a successful server response.
  // Keep failures observable so callers cannot claim a local-only logout.
  return requestJSON(apiPaths.authLogout, { method: "POST" });
}

/**
 * `params` must be typed explicitly: a bare `= null` default would infer the
 * parameter as `null` and make every call site passing a query object fail.
 */
export function apiURL(path: string, params: QueryParams = null): string {
  const query =
    params instanceof URLSearchParams
      ? params.toString()
      : new URLSearchParams(Object.entries(params ?? {}).map(([key, value]) => [key, value == null ? "" : String(value)])).toString();
  return query ? `${path}?${query}` : path;
}

/*
 * A 401 on anything but the auth handshake itself means the session cookie is
 * gone: the console was signed in, the server no longer agrees, and without a
 * signal every read on screen fails on its own and the page fills with error
 * states. It is a window event rather than a callback because `requestJSON` is
 * a plain module with no provider to talk to; `AuthProvider` listens for it and
 * puts the login screen back. The promise still rejects exactly as before, so
 * the call site that made the request still sees its own failure.
 */
export const UNAUTHORIZED_EVENT = "trajecta:unauthorized";

/*
 * The three paths whose 401 is an answer rather than an expiry: a rejected
 * sign-in, "this deployment has no auth" and "is this cookie still good" are
 * all supposed to answer 401, and the login screen already has a message for
 * each of them. Everything else - including /api/auth/me, whose 401 after a
 * login means the browser refused the cookie - is a session that ended.
 */
const UNAUTHORIZED_SILENT_PATHS = new Set([apiPaths.authLogin, apiPaths.authStatus, apiPaths.authCheck]);

export async function requestJSON<T = JSONPayload>(
  path: string,
  { method = "GET", headers = {}, body, signal }: JSONRequestOptions = {},
): Promise<T> {
  const requestHeaders = {
    ...headers,
  };
  const response = await fetch(path, {
    credentials: "same-origin",
    method,
    headers: requestHeaders,
    body,
    signal,
  });
  const payload = await response.json().catch(() => ({}));
  if (!response.ok) {
    // `window` is absent under `node --test`, which exercises this module with
    // a mocked fetch; a signal there would be a crash rather than a signal.
    if (
      response.status === 401 &&
      typeof window !== "undefined" &&
      typeof window.dispatchEvent === "function" &&
      typeof CustomEvent === "function" &&
      !UNAUTHORIZED_SILENT_PATHS.has(String(path).split("?")[0] ?? "")
    ) {
      window.dispatchEvent(new CustomEvent(UNAUTHORIZED_EVENT));
    }
    throw apiErrorFromResponse(response.status, payload);
  }
  return payload as T;
}

export function postJSON<T = JSONPayload>(path: string, payload?: unknown, options: JSONRequestOptions = {}): Promise<T> {
  return requestJSON<T>(path, {
    ...options,
    method: "POST",
    headers: {
      "Content-Type": "application/json",
      ...(options.headers || {}),
    },
    body: JSON.stringify(payload),
  });
}

export function putJSON<T = JSONPayload>(path: string, payload?: unknown, options: JSONRequestOptions = {}): Promise<T> {
  return requestJSON<T>(path, {
    ...options,
    method: "PUT",
    headers: {
      "Content-Type": "application/json",
      ...(options.headers || {}),
    },
    body: JSON.stringify(payload),
  });
}

export function patchJSON<T = JSONPayload>(path: string, payload?: unknown, options: JSONRequestOptions = {}): Promise<T> {
  return requestJSON<T>(path, {
    ...options,
    method: "PATCH",
    headers: {
      "Content-Type": "application/json",
      ...(options.headers || {}),
    },
    body: JSON.stringify(payload),
  });
}

export function deleteJSON<T = JSONPayload>(path: string, options: JSONRequestOptions = {}): Promise<T> {
  return requestJSON<T>(path, {
    ...options,
    method: "DELETE",
  });
}

export async function downloadBlob(path: string): Promise<Blob> {
  const response = await fetch(path, { credentials: "same-origin" });
  if (!response.ok) {
    const payload = await response.json().catch(() => ({}));
    throw apiErrorFromResponse(response.status, payload);
  }
  return response.blob();
}

// Hand a blob to the browser as a file. The anchor and the object URL must
// outlive the click: removing the anchor or revoking the URL in the same task
// cancels the download in Chromium before it has copied the blob, which shows
// up as a truncated or missing file on a fast machine.
export function saveBlob(blob: Blob, filename: string): void {
  const url = URL.createObjectURL(blob);
  const link = document.createElement("a");
  link.href = url;
  link.download = filename;
  link.rel = "noopener";
  document.body.appendChild(link);
  link.click();
  window.setTimeout(() => {
    link.remove();
    URL.revokeObjectURL(url);
  }, 10_000);
}
