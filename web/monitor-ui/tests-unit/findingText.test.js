import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { localizedFindingText } from "../src/features/quality/findingText.ts";

const finding = {
  category: "credential_leak",
  title: "Credential: openai.legacy_key",
  title_zh: "凭据：openai.legacy_key",
  description: "A value matching openai.legacy_key is strong enough to mask but appears in this trace.",
  description_zh: "匹配规则 openai.legacy_key 的值足以被遮蔽，但出现在了此 trace 中。",
};

describe("localizedFindingText", () => {
  it("uses the localized fields for the Chinese console", () => {
    assert.deepEqual(localizedFindingText(finding, "zh-CN"), {
      title: "凭据：openai.legacy_key",
      description: "匹配规则 openai.legacy_key 的值足以被遮蔽，但出现在了此 trace 中。",
    });
  });

  it("keeps the stored English fields for the English console", () => {
    assert.deepEqual(localizedFindingText(finding, "en"), {
      title: finding.title,
      description: finding.description,
    });
  });

  it("falls back to English fields when no translation exists", () => {
    assert.deepEqual(localizedFindingText({ category: "custom", title: "Custom finding", description: "Custom detail" }, "zh-CN"), {
      title: "Custom finding",
      description: "Custom detail",
    });
  });

  it("falls back to the category when a finding has no title", () => {
    assert.deepEqual(localizedFindingText({ category: "custom", title: "", description: "" }, "zh-CN"), {
      title: "custom",
      description: "",
    });
  });
});
