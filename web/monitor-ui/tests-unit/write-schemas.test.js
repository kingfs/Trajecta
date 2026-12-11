/*
 * Input contracts for writes. Each schema must accept the payload the console
 * actually sends and reject the obvious wrong shape; these are the forms'
 * boundary, so a regression here would let a bad PATCH reach the server.
 */
import assert from "node:assert/strict";
import { describe, it } from "node:test";

import * as schemas from "../src/lib/api/writeSchemas.ts";

const payloads = {
  loginInputSchema: { username: "admin", password: "secret" },
  passwordChangeInputSchema: { current_password: "old", new_password: "new" },
  detectorPluginToggleInputSchema: { id: "secretmask", enabled: false, force: true },
  modelEnableInputSchema: { model: "gpt-5", enabled: true },
  modelDetectInputSchema: { channel_id: 3, model: "gpt-5", overwrite: false },
  modelProtocolsInputSchema: { model: "gpt-5", protocols: { chat_completions: { enabled: true } } },
  secretSuppressionInputSchema: { rule: "cn-id", real: "110101199001011234", reason: "test fixture" },
  projectAliasInputSchema: { alias_key: "/work/a", canonical_key: "/work/b", canonical_root: "/work/b", note: "rename" },
  analysisBatchInputSchema: { mode: "async", limit: 1000, missing_usage: true },
  settingsWriteInputSchema: { queue: { fresh: { interval_ms: 500 } } },
};

describe("write input schemas", () => {
  it("exports a contract for every write shape", () => {
    const exported = Object.entries(schemas).filter(([, value]) => typeof value?.safeParse === "function");
    assert.deepEqual(
      exported.map(([name]) => name).sort(),
      Object.keys(payloads).sort(),
    );
  });

  for (const [name, schema] of Object.entries(schemas)) {
    if (typeof schema?.safeParse !== "function") continue;
    it(`${name} accepts its representative payload`, () => {
      assert.equal(schema.safeParse(payloads[name]).success, true, JSON.stringify(payloads[name]));
    });
  }

  it("rejects an empty login and a non-positive batch limit", () => {
    assert.equal(schemas.loginInputSchema.safeParse({ username: "", password: "x" }).success, false);
    assert.equal(schemas.analysisBatchInputSchema.safeParse({ mode: "async", limit: 0 }).success, false);
  });
});
