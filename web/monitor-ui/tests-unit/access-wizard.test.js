/*
 * The connect wizard: harness recipes and verification outcomes.
 *
 * This is the lane's most fake-able requirement - "show pass/fail" is easy to
 * draw with a hardcoded checkmark - so the tests pin the part that makes the
 * checks real: the exact endpoints the verification requests, and the rule that
 * turns each endpoint's payload into pass or fail with a reason. A recipe that
 * pointed a client at the wrong base URL (the Anthropic root versus /v1, or a
 * token header the proxy does not read) would otherwise only be caught by
 * squinting at the code.
 */
import assert from "node:assert/strict";
import { describe, it } from "node:test";

import {
  HARNESS_RECIPES,
  VERIFICATION_CHECK_IDS,
  VERIFICATION_ENDPOINTS,
  VERIFICATION_REQUESTS,
  authVerificationOutcome,
  channelVerificationOutcome,
  countActiveTokens,
  harnessRecipe,
  harnessWhere,
  isCrossOrigin,
  normalizeBaseURL,
  proxyProbeOutcome,
  recipeBaseURL,
  recipeEnvBlock,
  recipeRequest,
  verificationSummary,
} from "../src/routes/access/connectWizard.js";

const origin = "http://localhost:8080";

describe("verification endpoints", () => {
  it("pins the exact paths the wizard calls", () => {
    assert.deepEqual(VERIFICATION_ENDPOINTS, {
      proxy: "/v1/models",
      authStatus: "/api/auth/status",
      authTokens: "/api/auth/tokens",
      modelSquare: "/api/model-square",
      channelSettings: "/api/settings/channels",
    });
  });

  it("covers all three checks and never claims a check without a request", () => {
    assert.deepEqual(VERIFICATION_CHECK_IDS, ["proxy", "auth", "channels"]);
    for (const id of VERIFICATION_CHECK_IDS) {
      assert.ok(VERIFICATION_REQUESTS.some((request) => request.id === id), `no request for ${id}`);
    }
    for (const request of VERIFICATION_REQUESTS) {
      assert.equal(request.method, "GET");
      assert.ok(Object.values(VERIFICATION_ENDPOINTS).includes(request.endpoint));
      assert.ok(request.target === "proxy" || request.target === "monitor");
    }
  });
});

describe("harness recipes", () => {
  it("offers the six harnesses the design names", () => {
    assert.deepEqual(
      HARNESS_RECIPES.map((recipe) => recipe.id),
      ["claude-code", "codex", "openai-sdk", "anthropic-sdk", "gemini", "custom"],
    );
  });

  it("points each client at the base URL it actually needs", () => {
    assert.equal(recipeBaseURL(harnessRecipe("claude-code"), origin), "http://localhost:8080");
    assert.equal(recipeBaseURL(harnessRecipe("anthropic-sdk"), origin), "http://localhost:8080");
    assert.equal(recipeBaseURL(harnessRecipe("codex"), origin), "http://localhost:8080/v1");
    assert.equal(recipeBaseURL(harnessRecipe("openai-sdk"), origin), "http://localhost:8080/v1");
    assert.equal(recipeBaseURL(harnessRecipe("gemini"), origin), "http://localhost:8080");
    assert.equal(recipeBaseURL(harnessRecipe("custom"), origin), "http://localhost:8080");
  });

  it("wires a bearer token, never the x-api-key the proxy ignores", () => {
    const env = recipeEnvBlock(harnessRecipe("claude-code"), origin);
    assert.match(env, /export TRAJECTA_URL="http:\/\/localhost:8080"/);
    assert.match(env, /export TRAJECTA_TOKEN="sk-\.\.\."/);
    assert.match(env, /export ANTHROPIC_BASE_URL="http:\/\/localhost:8080"/);
    assert.match(env, /export ANTHROPIC_AUTH_TOKEN="\$TRAJECTA_TOKEN"/);
    // The token literal appears once; the harness lines reference the variable.
    assert.equal(env.match(/sk-\.\.\./g).length, 1);
  });

  it("keeps TRAJECTA_URL the origin, so a /v1 base_url cannot become /v1/v1", () => {
    const env = recipeEnvBlock(harnessRecipe("codex"), origin);
    assert.match(env, /export TRAJECTA_URL="http:\/\/localhost:8080"/);
    assert.match(env, /export OPENAI_BASE_URL="http:\/\/localhost:8080\/v1"/);
    assert.match(env, /export OPENAI_API_KEY="\$TRAJECTA_TOKEN"/);
    const request = recipeRequest(harnessRecipe("codex"));
    assert.ok(request.includes("$TRAJECTA_URL/v1/responses"));
    assert.ok(!request.includes("/v1/v1"));
  });

  it("keeps the request snippet on the documented entrypoint", () => {
    assert.match(recipeRequest(harnessRecipe("claude-code")), /\/v1\/messages/);
    assert.match(recipeRequest(harnessRecipe("codex")), /\/v1\/responses/);
    assert.match(recipeRequest(harnessRecipe("openai-sdk")), /chat\.completions\.create/);
    assert.match(recipeRequest(harnessRecipe("anthropic-sdk")), /messages\.create/);
    assert.match(recipeRequest(harnessRecipe("gemini")), /:generateContent/);
    assert.match(recipeRequest(harnessRecipe("custom")), /\/v1\/chat\/completions/);
    // Each snippet reads the token through the variable its own env block
    // exports: the curl recipes use the shell variable, the SDK recipes the
    // environment variable the SDK itself reads.
    const tokenRefs = {
      "claude-code": "$TRAJECTA_TOKEN",
      codex: "$TRAJECTA_TOKEN",
      "openai-sdk": 'os.environ["OPENAI_API_KEY"]',
      "anthropic-sdk": 'os.environ["ANTHROPIC_AUTH_TOKEN"]',
      gemini: "$TRAJECTA_TOKEN",
      custom: "$TRAJECTA_TOKEN",
    };
    for (const recipe of HARNESS_RECIPES) {
      assert.ok(recipeRequest(recipe).includes(tokenRefs[recipe.id]), `${recipe.id} snippet loses its token reference`);
    }
  });

  it("falls back to the first harness and trims a typed address", () => {
    assert.equal(harnessWhere("nope"), "claude-code");
    assert.equal(harnessWhere("codex"), "codex");
    assert.equal(harnessRecipe("missing").id, "claude-code");
    assert.equal(normalizeBaseURL(" http://localhost:9000/// "), "http://localhost:9000");
    assert.equal(normalizeBaseURL("", origin), origin);
  });

  it("detects a cross-origin address and an unparseable one", () => {
    assert.equal(isCrossOrigin("http://localhost:8080/v1/models", "http://localhost:8081"), true);
    assert.equal(isCrossOrigin("http://localhost:8080/v1/models", "http://localhost:8080"), false);
    assert.equal(isCrossOrigin("not a url", "http://localhost:8080"), true);
  });
});

describe("proxy reachability outcome", () => {
  it("passes a same-origin JSON answer and names a 401 as reachable", () => {
    const ok = proxyProbeOutcome({ crossOrigin: false, status: 200, contentType: "application/json" });
    assert.equal(ok.ok, true);
    const unauthorized = proxyProbeOutcome({ crossOrigin: false, status: 401, contentType: "application/json" });
    assert.equal(unauthorized.ok, true);
    assert.match(unauthorized.detail, /401/);
  });

  it("does not claim an unverifiable cross-origin address is down", () => {
    // The Monitor serves `connect-src 'self'`, so a cross-origin probe is
    // refused by the browser before it leaves: that is not evidence about the
    // proxy, and the reader gets a command instead of a red cross.
    const blocked = proxyProbeOutcome({ crossOrigin: true, errorMessage: "Failed to fetch" });
    assert.equal(blocked.reasonKey, "connect.verify.proxyCrossOriginBlocked");
    assert.equal(blocked.unknown, true);

    const sameOrigin = proxyProbeOutcome({ crossOrigin: false, errorMessage: "Failed to fetch" });
    assert.equal(sameOrigin.reasonKey, "connect.verify.proxyUnreachable");
    assert.ok(!sameOrigin.unknown);
  });

  it("fails when the address serves the Monitor UI instead of the proxy", () => {
    const outcome = proxyProbeOutcome({ crossOrigin: false, status: 200, contentType: "text/html; charset=utf-8" });
    assert.equal(outcome.ok, false);
    assert.equal(outcome.reasonKey, "connect.verify.notProxy");
  });

  it("passes an opaque cross-origin response and names a blocked probe precisely", () => {
    assert.equal(proxyProbeOutcome({ crossOrigin: true, status: 0 }).ok, true);
    // A cross-origin rejection is the browser's CSP refusing the request, not a
    // statement about the proxy: it is reported as unverifiable, with the
    // browser's own message kept as the detail.
    const blocked = proxyProbeOutcome({ crossOrigin: true, errorMessage: "Failed to fetch" });
    assert.equal(blocked.ok, false);
    assert.equal(blocked.reasonKey, "connect.verify.proxyCrossOriginBlocked");
    assert.equal(blocked.detail, "Failed to fetch");
    assert.equal(blocked.unknown, true);
  });
});

describe("auth outcome", () => {
  const active = { items: [{ status: "active" }, { status: "revoked" }] };

  it("counts only active tokens", () => {
    assert.equal(countActiveTokens(active), 1);
    assert.equal(countActiveTokens(null), 0);
  });

  it("passes when authentication is disabled", () => {
    const outcome = authVerificationOutcome({ statusPayload: { auth_required: false } });
    assert.equal(outcome.ok, true);
    assert.equal(outcome.reasonKey, "connect.verify.authDisabled");
  });

  it("passes with the active-token count when authentication is on", () => {
    const outcome = authVerificationOutcome({ statusPayload: { auth_required: true }, tokensPayload: active });
    assert.equal(outcome.ok, true);
    assert.deepEqual(outcome.params, { count: 1 });
  });

  it("fails precisely when authentication is on but the reader holds no token", () => {
    const outcome = authVerificationOutcome({ statusPayload: { auth_required: true }, tokensPayload: { items: [] } });
    assert.equal(outcome.ok, false);
    assert.equal(outcome.reasonKey, "connect.verify.authNoToken");
  });

  it("separates a dead session from an unreachable status read", () => {
    const session = authVerificationOutcome({
      statusPayload: { auth_required: true },
      sessionError: "request failed: 401",
    });
    assert.equal(session.reasonKey, "connect.verify.authSessionFailed");
    const unavailable = authVerificationOutcome({ errorMessage: "request failed: 502" });
    assert.equal(unavailable.reasonKey, "connect.verify.authUnavailable");
  });
});

describe("channel outcome", () => {
  it("passes with the available channel and model counts", () => {
    const outcome = channelVerificationOutcome({
      modelSquare: { summary: { channels: 2, available: 5 } },
    });
    assert.equal(outcome.ok, true);
    assert.deepEqual(outcome.params, { channels: 2, models: 5 });
  });

  it("distinguishes an empty deployment from one with nothing enabled", () => {
    const empty = channelVerificationOutcome({
      modelSquare: { summary: { channels: 0, available: 0 } },
      channelSettings: { initialized: false },
    });
    assert.equal(empty.ok, false);
    assert.equal(empty.reasonKey, "connect.verify.noChannelConfigured");
    const disabled = channelVerificationOutcome({
      modelSquare: { summary: { channels: 0, available: 0 } },
      channelSettings: { initialized: true },
    });
    assert.equal(disabled.reasonKey, "connect.verify.noAvailableChannel");
  });

  it("fails on an unreadable model square", () => {
    const outcome = channelVerificationOutcome({ errorMessage: "request failed: 500" });
    assert.equal(outcome.ok, false);
    assert.equal(outcome.reasonKey, "connect.verify.channelsUnavailable");
  });
});

describe("verification summary", () => {
  it("is settled only when no check is still running, and passes only when none failed", () => {
    assert.deepEqual(verificationSummary({ proxy: { status: "running" }, auth: { status: "pass" } }), {
      settled: false,
      failed: 0,
      unknown: 0,
      allPassed: false,
    });
    assert.deepEqual(verificationSummary({ proxy: { status: "pass" }, auth: { status: "pass" } }), {
      settled: true,
      failed: 0,
      unknown: 0,
      allPassed: true,
    });
    assert.deepEqual(verificationSummary({ proxy: { status: "fail" }, auth: { status: "pass" } }), {
      settled: true,
      failed: 1,
      unknown: 0,
      allPassed: false,
    });
    // An unverifiable check is neither a pass nor a failure: the deployment
    // summary must not turn red because the browser was not allowed to ask.
    assert.deepEqual(verificationSummary({ proxy: { status: "fail", unknown: true }, auth: { status: "pass" } }), {
      settled: true,
      failed: 0,
      unknown: 1,
      allPassed: false,
    });
  });
});
