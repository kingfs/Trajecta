/*
 * Pure helpers behind the System page's Operation Audit tab.
 *
 * The Playwright spec can only prove that one mocked payload reaches the
 * table; these assertions pin the rules the page relies on for every payload:
 * which query params are sent, how the page-size control is clamped, how the
 * safe actor/target columns are projected and how a change summary is rendered
 * without ever interpolating raw HTML.
 */
import assert from "node:assert/strict";
import { describe, it } from "node:test";

import {
  buildOperationAuditParams,
  buildOperationAuditURL,
  normalizeOperationAuditLimit,
  OPERATION_AUDIT_DEFAULT_LIMIT,
  OPERATION_AUDIT_MAX_LIMIT,
  OPERATION_AUDIT_OUTCOMES,
  OPERATION_AUDIT_SOURCES,
  operationAuditActiveFilterCount,
  operationAuditActorView,
  operationAuditChangeSummaryCompact,
  operationAuditChangeSummaryCount,
  operationAuditChangeSummaryPretty,
  operationAuditOutcomeLabelKey,
  operationAuditOutcomeTone,
  operationAuditRoleLabelKey,
  operationAuditRouteView,
  operationAuditSourceLabelKey,
  operationAuditSourceTone,
  operationAuditTargetView,
  operationAuditTokenRef,
} from "../src/lib/operationAudits.ts";

describe("operation audit constants", () => {
  it("matches the endpoint contract's default and maximum page size", () => {
    assert.equal(OPERATION_AUDIT_DEFAULT_LIMIT, 50);
    assert.equal(OPERATION_AUDIT_MAX_LIMIT, 200);
  });

  it("lists the closed source and outcome vocabularies", () => {
    assert.deepEqual([...OPERATION_AUDIT_SOURCES], ["monitor", "cli", "mcp", "system"]);
    assert.deepEqual([...OPERATION_AUDIT_OUTCOMES], ["success", "failure", "denied"]);
  });
});

describe("normalizeOperationAuditLimit", () => {
  it("falls back to the default for an empty or non-numeric draft", () => {
    for (const value of [undefined, null, "", "   ", "abc", Number.NaN, Number.POSITIVE_INFINITY]) {
      assert.equal(normalizeOperationAuditLimit(value), OPERATION_AUDIT_DEFAULT_LIMIT, `${String(value)} should default`);
    }
  });

  it("clamps values into the endpoint's 1..200 range and truncates fractions", () => {
    assert.equal(normalizeOperationAuditLimit(1), 1);
    assert.equal(normalizeOperationAuditLimit("25"), 25);
    assert.equal(normalizeOperationAuditLimit(200), 200);
    assert.equal(normalizeOperationAuditLimit(201), 200);
    assert.equal(normalizeOperationAuditLimit("999"), 200);
    assert.equal(normalizeOperationAuditLimit(0), 1);
    assert.equal(normalizeOperationAuditLimit(-5), 1);
    assert.equal(normalizeOperationAuditLimit(2.9), 2);
    assert.equal(normalizeOperationAuditLimit("2.9"), 2);
  });
});

describe("buildOperationAuditParams", () => {
  it("sends only non-empty filters in a stable order and always includes the limit", () => {
    const params = buildOperationAuditParams({
      q: "  channel update  ",
      source: " Monitor ",
      outcome: "FAILURE",
      actor: " alice ",
      action: " channel.update ",
      target_type: " channel ",
      target_id: " openai-primary ",
      since: " 2026-12-01 ",
      until: "2026-12-31",
      limit: "25",
      cursor: " Y3Vyc29y ",
    });
    assert.deepEqual(
      [...params.keys()],
      ["q", "source", "outcome", "actor", "action", "target_type", "target_id", "since", "until", "limit", "cursor"],
    );
    assert.equal(params.get("q"), "channel update");
    assert.equal(params.get("source"), "monitor");
    assert.equal(params.get("outcome"), "failure");
    assert.equal(params.get("actor"), "alice");
    assert.equal(params.get("action"), "channel.update");
    assert.equal(params.get("target_type"), "channel");
    assert.equal(params.get("target_id"), "openai-primary");
    assert.equal(params.get("since"), "2026-12-01");
    assert.equal(params.get("until"), "2026-12-31");
    assert.equal(params.get("limit"), "25");
    assert.equal(params.get("cursor"), "Y3Vyc29y");
  });

  it("omits blank filters and always sends limit=50 when no limit is on screen", () => {
    const params = buildOperationAuditParams({ q: "   ", actor: "", limit: "" });
    assert.deepEqual([...params.entries()], [["limit", "50"]]);
    assert.deepEqual([...buildOperationAuditParams().entries()], [["limit", "50"]]);
  });

  it("clamps the limit instead of sending a value the endpoint would reject", () => {
    assert.equal(buildOperationAuditParams({ limit: "0" }).get("limit"), "1");
    assert.equal(buildOperationAuditParams({ limit: "500" }).get("limit"), "200");
    assert.equal(buildOperationAuditParams({ limit: "abc" }).get("limit"), "50");
  });

  it("does not send the cursor on the first page", () => {
    assert.equal(buildOperationAuditParams({ cursor: "   " }).has("cursor"), false);
    assert.equal(buildOperationAuditParams({ cursor: "abc" }).get("cursor"), "abc");
  });

  it("builds the admin audit endpoint URL with the same query", () => {
    const url = buildOperationAuditURL({ q: "hello world", outcome: "denied", limit: 25 });
    const parsed = new URL(url, "http://monitor.test");
    assert.equal(parsed.pathname, "/api/operation-audits");
    assert.deepEqual(Object.fromEntries(parsed.searchParams.entries()), {
      q: "hello world",
      outcome: "denied",
      limit: "25",
    });
    assert.equal(buildOperationAuditURL(), "/api/operation-audits?limit=50");
  });
});

describe("operationAuditActiveFilterCount", () => {
  it("counts only the nine narrowing filters, trimmed", () => {
    assert.equal(operationAuditActiveFilterCount({}), 0);
    assert.equal(operationAuditActiveFilterCount({ q: "  ", source: "", limit: 200, cursor: "abc" }), 0);
    assert.equal(
      operationAuditActiveFilterCount({
        q: "x",
        source: "monitor",
        outcome: "success",
        actor: "admin",
        action: "channel.update",
        target_type: "channel",
        target_id: "c1",
        since: "2026-12-01",
        until: "2026-12-31",
        limit: 200,
        cursor: "ignored",
      }),
      9,
    );
  });
});

describe("source, outcome and role labels", () => {
  it("maps known sources to their dictionary keys and tones, case-insensitively", () => {
    assert.equal(operationAuditSourceLabelKey("monitor"), "system.auditSourceMonitor");
    assert.equal(operationAuditSourceLabelKey(" Monitor "), "system.auditSourceMonitor");
    assert.equal(operationAuditSourceLabelKey("cli"), "system.auditSourceCli");
    assert.equal(operationAuditSourceLabelKey("mcp"), "system.auditSourceMcp");
    assert.equal(operationAuditSourceLabelKey("system"), "system.auditSourceSystem");
    assert.equal(operationAuditSourceLabelKey("unknown"), "");
    assert.equal(operationAuditSourceLabelKey(""), "");
    assert.equal(operationAuditSourceTone("monitor"), "accent");
    assert.equal(operationAuditSourceTone("cli"), "default");
    assert.equal(operationAuditSourceTone("mcp"), "blue");
    assert.equal(operationAuditSourceTone("system"), "gold");
    assert.equal(operationAuditSourceTone("unknown"), "default");
  });

  it("maps known outcomes to their dictionary keys and tones", () => {
    assert.equal(operationAuditOutcomeLabelKey("success"), "system.auditOutcomeSuccess");
    assert.equal(operationAuditOutcomeLabelKey("FAILURE"), "system.auditOutcomeFailure");
    assert.equal(operationAuditOutcomeLabelKey("denied"), "system.auditOutcomeDenied");
    assert.equal(operationAuditOutcomeLabelKey("other"), "");
    assert.equal(operationAuditOutcomeTone("success"), "green");
    assert.equal(operationAuditOutcomeTone("failure"), "gold");
    assert.equal(operationAuditOutcomeTone("denied"), "danger");
    assert.equal(operationAuditOutcomeTone("other"), "default");
  });

  it("maps the known user roles and leaves unknown roles raw", () => {
    assert.equal(operationAuditRoleLabelKey("admin"), "system.auditRoleAdmin");
    assert.equal(operationAuditRoleLabelKey("VIEWER"), "system.auditRoleViewer");
    assert.equal(operationAuditRoleLabelKey("local"), "system.auditRoleLocal");
    assert.equal(operationAuditRoleLabelKey("auditor"), "");
    assert.equal(operationAuditRoleLabelKey(""), "");
  });
});

describe("actor projection", () => {
  it("reads a Monitor user name and role", () => {
    const actor = operationAuditActorView({
      actor_username: " alice ",
      actor_role: "admin",
      actor_user_id: 12,
      actor_token_id: 0,
      actor_token_prefix: "",
    });
    assert.deepEqual(actor, {
      username: "alice",
      role: "admin",
      roleKey: "system.auditRoleAdmin",
      tokenID: 0,
      tokenPrefix: "",
    });
    assert.equal(operationAuditTokenRef(actor), "");
  });

  it("reads a token prefix and id when there is no user name", () => {
    const actor = operationAuditActorView({
      actor_username: "",
      actor_role: "",
      actor_token_id: 7,
      actor_token_prefix: " sk-abc123 ",
    });
    assert.equal(actor.username, "");
    assert.equal(actor.roleKey, "");
    assert.equal(actor.tokenID, 7);
    assert.equal(operationAuditTokenRef(actor), "sk-abc123 · #7");
  });

  it("formats whichever token parts are present", () => {
    assert.equal(operationAuditTokenRef({ tokenID: 7, tokenPrefix: "" }), "#7");
    assert.equal(operationAuditTokenRef({ tokenID: 0, tokenPrefix: "sk-abc" }), "sk-abc");
    assert.equal(operationAuditTokenRef({ tokenID: 0, tokenPrefix: "" }), "");
  });
});

describe("target and route projection", () => {
  it("keeps label, type and id without inventing a missing one", () => {
    assert.deepEqual(
      operationAuditTargetView({ target_label: " OpenAI Primary ", target_type: "channel", target_id: "openai-primary" }),
      {
        primary: "OpenAI Primary",
        secondary: "channel · openai-primary",
        type: "channel",
        id: "openai-primary",
        label: "OpenAI Primary",
      },
    );
    assert.deepEqual(operationAuditTargetView({ target_type: "channel", target_id: "openai-primary" }), {
      primary: "openai-primary",
      secondary: "channel",
      type: "channel",
      id: "openai-primary",
      label: "",
    });
    assert.deepEqual(operationAuditTargetView({ target_label: "Only label" }), {
      primary: "Only label",
      secondary: "",
      type: "",
      id: "",
      label: "Only label",
    });
    assert.deepEqual(operationAuditTargetView({ target_type: "channel" }), {
      primary: "channel",
      secondary: "",
      type: "channel",
      id: "",
      label: "",
    });
    assert.deepEqual(operationAuditTargetView({}), { primary: "", secondary: "", type: "", id: "", label: "" });
  });

  it("trims the method and route and accepts CLI/MCP rows with neither", () => {
    assert.deepEqual(operationAuditRouteView({ http_method: " PATCH ", route_pattern: " /api/channels/{id} " }), {
      method: "PATCH",
      route: "/api/channels/{id}",
    });
    assert.deepEqual(operationAuditRouteView({}), { method: "", route: "" });
  });
});

describe("change summary formatting", () => {
  it("counts top-level keys and treats non-objects as empty", () => {
    assert.equal(operationAuditChangeSummaryCount({}), 0);
    assert.equal(operationAuditChangeSummaryCount({ b: 2, a: 1 }), 2);
    assert.equal(operationAuditChangeSummaryCount(null), 0);
    assert.equal(operationAuditChangeSummaryCount(["not", "a", "map"]), 0);
    assert.equal(operationAuditChangeSummaryCount("text"), 0);
  });

  it("renders deterministic compact JSON sorted by key", () => {
    assert.equal(operationAuditChangeSummaryCompact({}), "");
    assert.equal(operationAuditChangeSummaryCompact({ b: 2, a: 1 }), '{"a":1,"b":2}');
    assert.equal(operationAuditChangeSummaryCompact({ a: 1, b: 2 }), '{"a":1,"b":2}');
    assert.equal(
      operationAuditChangeSummaryCompact({ z: { enabled: true, note: 'say "hi"' }, a: ["x", "y"] }),
      '{"a":["x","y"],"z":{"enabled":true,"note":"say \\"hi\\""}}',
    );
  });

  it("renders indented JSON for the expandable detail", () => {
    const pretty = operationAuditChangeSummaryPretty({ b: { y: 2, x: 1 }, a: true });
    assert.equal(pretty, '{\n  "a": true,\n  "b": {\n    "y": 2,\n    "x": 1\n  }\n}');
    assert.deepEqual(JSON.parse(pretty), { a: true, b: { y: 2, x: 1 } });
    assert.equal(operationAuditChangeSummaryPretty({}), "");
  });

  it("never throws on a non-serializable value", () => {
    const circular = {};
    circular.self = circular;
    assert.equal(operationAuditChangeSummaryCompact(circular), "");
    assert.equal(operationAuditChangeSummaryPretty(circular), "");
  });
});
