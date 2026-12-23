import assert from "node:assert/strict";
import { test } from "node:test";

import { parseAllowedModels, parseRPMLimit, tokenPolicyView } from "../src/lib/tokenPolicy.ts";

test("parseAllowedModels trims, drops blanks and dedupes case-insensitively", () => {
  assert.deepEqual(parseAllowedModels(" gpt-4o-mini, GPT-4O-MINI ,, claude-sonnet-4-5 "), [
    "gpt-4o-mini",
    "claude-sonnet-4-5",
  ]);
  assert.deepEqual(parseAllowedModels("   , "), []);
  assert.deepEqual(parseAllowedModels(""), []);
});

test("parseRPMLimit treats empty as unlimited and rejects non-integer or negative input", () => {
  assert.equal(parseRPMLimit(""), 0);
  assert.equal(parseRPMLimit("   "), 0);
  assert.equal(parseRPMLimit("0"), 0);
  assert.equal(parseRPMLimit(" 60 "), 60);
  assert.equal(parseRPMLimit("-1"), null);
  assert.equal(parseRPMLimit("1.5"), null);
  assert.equal(parseRPMLimit("60rpm"), null);
  assert.equal(parseRPMLimit("9007199254740993"), null);
});

test("tokenPolicyView tolerates legacy rows without the new fields", () => {
  assert.deepEqual(tokenPolicyView({}), { models: [], rpm: 0 });
  assert.deepEqual(tokenPolicyView({ allowed_models: null, rpm_limit: null }), { models: [], rpm: 0 });
  assert.deepEqual(tokenPolicyView({ allowed_models: ["gpt-4o-mini", " "], rpm_limit: 60 }), {
    models: ["gpt-4o-mini"],
    rpm: 60,
  });
  assert.deepEqual(tokenPolicyView({ rpm_limit: -5 }), { models: [], rpm: 0 });
});
