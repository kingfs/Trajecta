/*
 * Namespace-level parity for the ported locale structure.
 *
 * `i18n.test.js` checks the flattened tables the app actually looks up. This
 * test checks the files the flattening is built from: a key added to one
 * language's namespace (or duplicated across two namespaces) survives the
 * flatten and can silently shadow a translation in the other language.
 */
import assert from "node:assert/strict";
import { describe, it } from "node:test";

const NAMESPACES = [
  "shell",
  "common",
  "live",
  "traffic",
  "sessions",
  "trace",
  "channels",
  "models",
  "quality",
  "plugins",
  "access",
  "events",
  "about",
  "system",
];

const LANGUAGES = ["en", "zh-CN"];

async function load(language) {
  const tables = {};
  for (const namespace of NAMESPACES) {
    const module = await import(`../src/locales/${language}/${namespace}.ts`);
    tables[namespace] = module.default;
  }
  return tables;
}

describe("locale namespaces", () => {
  it("ships the same 14 namespaces in both languages", async () => {
    for (const language of LANGUAGES) {
      const tables = await load(language);
      assert.deepEqual(Object.keys(tables).sort(), [...NAMESPACES].sort(), `${language} namespace set differs`);
    }
  });

  it("has identical keys per namespace in en and zh-CN", async () => {
    const english = await load("en");
    const chinese = await load("zh-CN");
    for (const namespace of NAMESPACES) {
      assert.deepEqual(
        Object.keys(chinese[namespace]).sort(),
        Object.keys(english[namespace]).sort(),
        `${namespace} keys differ between languages`,
      );
      for (const [key, value] of Object.entries(english[namespace])) {
        assert.equal(typeof value, "string", `en/${namespace}/${key} is not a string`);
        assert.notEqual(value.trim(), "", `en/${namespace}/${key} is empty`);
        assert.notEqual(chinese[namespace][key].trim(), "", `zh-CN/${namespace}/${key} is empty`);
      }
    }
  });

  it("does not duplicate a key across namespaces", async () => {
    for (const language of LANGUAGES) {
      const tables = await load(language);
      const seen = new Map();
      for (const namespace of NAMESPACES) {
        for (const key of Object.keys(tables[namespace])) {
          assert.ok(!seen.has(key), `${language}/${key} appears in ${seen.get(key)} and ${namespace}`);
          seen.set(key, namespace);
        }
      }
<<<<<<< HEAD
      assert.equal(seen.size, 2438, `${language} flattened key count changed`);
=======
      // 2531: the page-rewrite branch's 2562 keys minus the 31 keys of the
      // Monitor TLS page that v3.6.1 removed (TLS is terminated in-process by
      // internal/tlsutil, so there is no certificate page to caption), plus the
      // keys the five-tab system page needs in place of the deleted six-tab set.
      assert.equal(seen.size, 2531, `${language} flattened key count changed`);
>>>>>>> review/pr-58
    }
  });
});
