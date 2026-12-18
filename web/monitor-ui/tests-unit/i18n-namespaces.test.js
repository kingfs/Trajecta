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
      // 2563: P-34 restored models.imageBadge (Vision) on the new-UI model views;
      // 2562: session tab labels (timeline/usage);
      // 2560: channel row action keys (saved/saveFailed/deleted/deleteHint);
      // 2556: 3.38 added project health keys;
      // 2550: 3.36 added system runtime/status keys;
      // 2544: 3.34 added quality.noMasks;
      // 2543: 3.33 added audit.runAnalysis;
      // 2542: 3.32 added quality issue/security/migrated keys;
      // 2538: 3.30 added routing.strategy/limits/inspector;
      // 2535: 3.29 added models.noneDetail/goToChannels;
      // 2533: 3.28 added models.facts/channelsCount;
      // 2531: 3.27 added model inventory keys;
      // 2525: 3.25 added channel detail keys;
      // 2517: 3.24 added providers.allStatuses;
      // 2516: 3.23 added common.delete;
      // 2515: 3.22 added providers.status/lastProbe/notProbed and common.open;
      // 2511: 3.21 added overview.liveMode;
      // 2510: 3.20 added breakdown/empty/dimension keys;
      // 2498: 3.19 added overview.pending and metric.latency;
      // 2496: 3.14 added common.clearAll;
      // 2495: 3.13 added common.latency/route and traceList.empty;
      // 2492: 3.12 added sessionDetail.exportAtif/exportFull;
      // 2490: 3.11 added sessionDetail.noUsage/goToChannels;
      // 2488: 3.6 added resources.noResources;
      // 2487: 3.5 added common.search and traceDetail.rawClipped;
      // 2485: 3.2 added the truncated-cassette hint;
      // 2484: 2.16 added the five group labels and three destination labels
      // (2478 after 2.11's ErrorBoundary strings).
      assert.equal(seen.size, 2563, `${language} flattened key count changed`);
    }
  });
});
