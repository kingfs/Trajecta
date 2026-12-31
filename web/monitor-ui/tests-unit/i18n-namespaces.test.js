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
  "playground",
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
  it("ships the same 15 namespaces in both languages", async () => {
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
      // 2453: design-system added common.filtersCount (collapsible FilterBar),
      // page-structure added common.search / traceDetail.rawClipped /
      // traceDetail.searchMatches, and reliability adds the render-error keys.
      // The information-architecture merge adds 11 more (routing page labels,
      // five navigation groups, merged system/quality tab labels and the
      // security section switch); every one exists in both languages.
      // The models layout migration adds 9 (inventory tab, empty state,
      // context/protocols/availability labels and the facts card).
      // UI-12 adds the 10 system status-summary and project-detection keys;
      // every one exists in both languages.
      // The live-page cleanup removes live.window and adds the clear-list and
      // pause/resume hint keys (+3 -1).
      // The connectivity test's inconclusive `unknown` status adds
      // channelDetail.testStatusUnknown and the neutral report summary add
      // channelDetail.testSummaryInconclusive (+2).
      // The Overview onboarding checklist adds 20 `overview.onboarding.*`
      // keys (title/description/progress, collapse/expand, status, error and
      // three titles/details/actions plus the completed trace action).
      // The routing inspector adds 10 candidate/health/fallback labels (weight,
      // priority, channel/model health, available_at, fallback order, alias
      // chain, selected tier, disabled-channel and single-list notes).
      // The 15a timeline overlay adds eight steps.* keys for the context
      // curve, its peak label, tooltip/aria text and the tools-lane gap note
      // (+8).
      // B2-6 adds the 10 token policy keys (allowed models, RPM limit and the
      // list's policy column labels); every one exists in both languages.
      // The auth screen removes six explanatory/token-internal strings and
      // adds four sign-in progress/browser/session/service messages (-2).
      // Second-batch integration calibrates the combined count against the
      // merged locale tables (2533 keys in each language).
      // The channels page split adds 8 providers.* keys (tab config/usage,
      // usage totals, active/disabled empty states and the disabled heading).
      // Localizing the trace failure summary adds 8 traceDetail.failure*
      // keys (Provider Error, Refusal, Trace Error, HTTP Failure titles and
      // summaries); every one exists in both languages.
      // Channel source and secret-storage labels localize two more values
      // (encrypted-local / plaintext-local) that used to render as raw enum
      // strings in the Chinese console.
      // The channels usage tab's zero-traffic empty state adds
      // providers.noUsage / providers.noUsageDetail (+2).
      // The API usage quality panel adds 38 overview.usage* keys (dimension,
      // sort, summary, hotspots, trend, states, drill-down and traffic links).
      // The Operation Audit tab (#120b) adds 52 system.audit* /
      // system.tabOperationAudits keys for its filters, table, paging and
      // empty/error states; every one exists in both languages.
      // The content-safety detection plugins add 8 plugins.kind.* labels
      // (hidden content, terminal escape, prompt injection, canary, dangerous
      // link, network endpoint, PII candidate, encoded payload).
      // The trace filter rework adds 10 keys: 8 common.* option/search/clear
      // labels, requests.channel and requests.parseUnsupported.
      // Lazy merge-target loading adds projects.mergeLoading (+1). The queue
      // panel drops the fresh/reanalysis polling fields and the removed keys
      // (-8) while naming the NATS dispatch section (+1), so the count is -7.
      // The System page's service-status tab adds six keys (tab label, three
      // service descriptions, the non-PostgreSQL note and the host-metrics
      // warning), removes the old status-summary label and reuses the existing
      // status labels, so the net count is +5.
      // The analysis queue redesign adds 35 keys (status/statistics/backfill
      // headings, transport/topic labels, and the configuration dialog) while
      // retiring four old inline-form labels, so the net count is +31.
      // The async messaging rework adds four labels: the in-memory queue mode
      // plus the three durable event topics (fresh recording, historical
      // recording and mask audit), so the count is +4.
      // The channel API-key pool adds 45 channelDetail.credential* keys: the
      // panel title/subtitle, singular and plural counts, primary-key label
      // and hint, four routing states, quota-rest deadline/reason,
      // empty/legacy states, and the add/edit/toggle/reorder/delete labels,
      // confirmations and errors.
      // T5 removes nine dead keys: the retired TLS page's eight leftovers
      // (upload action, three states, three labels and the day formatter) and
      // routing.selectionPolicy, whose control is gone from the Routing page.
      // T1 adds eight queue-health keys (section heading, reanalysis
      // queued/running, oldest queued wait and detail, stuck running, its
      // detail and the manual-recovery hint).
      // The Overview summary cleanup adds overview.totalRequestTime,
      // overview.p95Total, overview.peakMarker and overview.peakMinute (+4)
      // for the latency cell, curve markers and the rate chart's minute peak.
      // The Live operations cleanup adds live.kpiError (+1) for the shared KPI
      // strip's own error title, and removes the now-unused overview.rateDetail
      // (-1) as both rate cells share the summary definition.
      // The Browser Playground (#13b) adds 40 playground.* keys plus
      // nav.playground (+41). Its dropdown follow-up adds
      // playground.modelLoading and playground.modelEmpty (+2).
      assert.equal(seen.size, 2786, `${language} flattened key count changed`);
    }
  });
});
