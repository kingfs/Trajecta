import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { describe, it } from "node:test";

import { BREAKDOWN_COLUMNS, breakdownMax, breakdownShare } from "../src/entities/breakdown/breakdownModel.ts";
import { STEP_COLUMNS, stepMobileLines, stepTokens } from "../src/entities/session/stepsModel.ts";
import { displayValue, MASK_COLUMNS } from "../src/entities/mask/maskModel.ts";

const read = (path) => readFileSync(new URL(path, import.meta.url), "utf8");

describe("BreakdownTable", () => {
  it("scales bars against the largest row", () => {
    assert.equal(breakdownShare(50, 100), 0.5);
    assert.equal(breakdownShare(0, 100), 0);
    assert.equal(breakdownShare(10, 0), 0);
    assert.equal(breakdownMax([{ key: "a", label: "a", value: 10 }, { key: "b", label: "b", value: 30 }]), 30);
  });

  it("declares three columns and renders an empty slot", () => {
    assert.deepEqual([...BREAKDOWN_COLUMNS], ["label", "value", "share"]);
    const source = read("../src/entities/breakdown/BreakdownTable.tsx");
    assert.match(source, /rows\.length === 0/);
    assert.doesNotMatch(source, /useJSON|fetch\(/);
  });
});

describe("StepsPanel", () => {
  it("declares the numeric columns and two mobile lines", () => {
    assert.deepEqual([...STEP_COLUMNS], ["step", "role_model", "latency", "tokens"]);
    const [first, second] = stepMobileLines({ step: 2, turn: 1, role: "assistant", model: "gpt-5", duration_ms: 1200 });
    assert.match(first, /#2/);
    assert.match(second, /1200ms/);
  });

  it("falls back to the row index and does not invent token totals", () => {
    const [first, second] = stepMobileLines({}, 2);
    assert.equal(first, "#3");
    assert.equal(second, "");
    assert.equal(stepTokens({}), undefined);
    assert.equal(stepTokens({ prompt_tokens: null, completion_tokens: 5 }), 5);
    assert.equal(stepTokens({ prompt_tokens: 0, completion_tokens: 0 }), 0);
  });

  it("does not parse cassettes", () => {
    const source = read("../src/entities/session/StepsPanel.tsx");
    assert.doesNotMatch(source, /useJSON|fetch\(|ParseLogFile/);
    assert.match(source, /steps\.length === 0/);
  });
});

describe("CredentialMaskTable", () => {
  const row = { key: "1", rule: "generic_sk_dash", masked: "sk-***", reveal: "sk-real" };

  it("shows the masked value unless revealed", () => {
    assert.equal(displayValue(row, false), "sk-***");
    assert.equal(displayValue(row, true), "sk-real");
    assert.equal(displayValue({ ...row, reveal: undefined }, true), "sk-***");
  });

  it("declares four columns and reveals only through the injected action", () => {
    assert.deepEqual([...MASK_COLUMNS], ["rule", "value", "count", "last_seen"]);
    const source = read("../src/entities/mask/CredentialMaskTable.tsx");
    assert.match(source, /displayValue\(row, revealed\)/);
    assert.match(source, /onReveal/);
    assert.doesNotMatch(source, /useJSON|fetch\(/);
  });
});
