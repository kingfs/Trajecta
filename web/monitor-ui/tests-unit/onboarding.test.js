import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { describe, it } from "node:test";

import { apiPaths } from "../src/lib/api.ts";
import {
  ONBOARDING_STEP_KEYS,
  onboardingChecklistSteps,
  onboardingCollapsedKey,
  onboardingNextStep,
  onboardingProgress,
  onboardingStepLink,
  readOnboardingCollapsed,
  writeOnboardingCollapsed,
} from "../src/lib/onboarding.ts";
import { realtimeTopicForURL } from "../src/lib/realtime.ts";
import enLive from "../src/locales/en/live.ts";
import zhLive from "../src/locales/zh-CN/live.ts";

const component = readFileSync(new URL("../src/features/overview/OnboardingChecklist.tsx", import.meta.url), "utf8");
const overviewPage = readFileSync(new URL("../src/routes/OverviewPage.tsx", import.meta.url), "utf8");

describe("onboarding checklist model", () => {
  it("links each step to its destination and the first trace only when one exists", () => {
    assert.equal(onboardingStepLink("channel"), "/channels");
    assert.equal(onboardingStepLink("token"), "/connect?tab=tokens");
    assert.equal(onboardingStepLink("trace"), "/traces");
    assert.equal(onboardingStepLink("trace", "trace-123"), "/traces/trace-123");
    assert.equal(onboardingStepLink("trace", "trace/with space"), "/traces/trace%2Fwith%20space");
    assert.equal(onboardingStepLink("trace", "   "), "/traces");
    assert.equal(onboardingStepLink("trace", null), "/traces");
  });

  it("orders the three canonical steps and fills a partial payload safely", () => {
    assert.deepEqual([...ONBOARDING_STEP_KEYS], ["channel", "token", "trace"]);
    const steps = onboardingChecklistSteps([
      { key: "trace", done: true, first_trace_id: "first-1" },
      { key: "channel", done: true },
      { key: "something-else", done: true },
    ]);
    assert.deepEqual(
      steps.map((step) => step.key),
      ["channel", "token", "trace"],
    );
    assert.deepEqual(
      steps.map((step) => step.done),
      [true, false, true],
    );
    assert.equal(steps[2].first_trace_id, "first-1");
    assert.deepEqual(
      onboardingChecklistSteps(undefined).map((step) => step.done),
      [false, false, false],
    );
  });

  it("counts progress and picks the next unfinished step", () => {
    assert.deepEqual(onboardingProgress([{ done: true }, { done: false }, { done: false }]), {
      completed: 1,
      total: 3,
      allDone: false,
    });
    assert.deepEqual(onboardingProgress([{ done: true }, { done: true }, { done: true }]), {
      completed: 3,
      total: 3,
      allDone: true,
    });
    assert.deepEqual(onboardingProgress([]), { completed: 0, total: 0, allDone: false });
    assert.equal(
      onboardingNextStep([
        { key: "channel", done: true },
        { key: "token", done: false },
        { key: "trace", done: false },
      ]),
      "token",
    );
    assert.equal(
      onboardingNextStep([
        { key: "channel", done: true },
        { key: "token", done: true },
        { key: "trace", done: true },
      ]),
      "",
    );
  });

  it("scopes the collapse preference to the signed-in username", () => {
    assert.match(onboardingCollapsedKey("admin"), /^trajecta\.monitor\.onboarding\.collapsed\.admin$/);
    assert.notEqual(onboardingCollapsedKey("admin"), onboardingCollapsedKey("other"));
    assert.equal(onboardingCollapsedKey("Admin"), onboardingCollapsedKey("admin"));
    assert.equal(onboardingCollapsedKey(""), onboardingCollapsedKey(null));
    assert.equal(onboardingCollapsedKey("a b@c"), "trajecta.monitor.onboarding.collapsed.a%20b%40c");
  });

  it("persists manual collapse per user and tolerates blocked storage", () => {
    const storage = new Map();
    const previousWindow = globalThis.window;
    globalThis.window = {
      localStorage: {
        getItem: (key) => (storage.has(key) ? storage.get(key) : null),
        setItem: (key, value) => {
          storage.set(key, String(value));
        },
        removeItem: (key) => {
          storage.delete(key);
        },
      },
    };
    try {
      assert.equal(readOnboardingCollapsed("admin"), false);
      writeOnboardingCollapsed("admin", true);
      assert.equal(readOnboardingCollapsed("admin"), true);
      assert.equal(readOnboardingCollapsed("other"), false);
      assert.equal(storage.get(onboardingCollapsedKey("admin")), "true");

      writeOnboardingCollapsed("admin", false);
      assert.equal(readOnboardingCollapsed("admin"), false);
      assert.equal(storage.get(onboardingCollapsedKey("admin")), "false");

      globalThis.window = {
        localStorage: {
          getItem() {
            throw new Error("storage blocked");
          },
          setItem() {
            throw new Error("storage blocked");
          },
        },
      };
      assert.equal(readOnboardingCollapsed("admin"), false);
      assert.doesNotThrow(() => writeOnboardingCollapsed("admin", true));
    } finally {
      if (previousWindow === undefined) {
        delete globalThis.window;
      } else {
        globalThis.window = previousWindow;
      }
    }
  });
});

describe("Overview onboarding checklist UI contract", () => {
  it("reads the authenticated onboarding endpoint separately from the overview payload", () => {
    assert.equal(apiPaths.onboarding, "/api/onboarding");
    assert.equal(realtimeTopicForURL(apiPaths.onboarding), "traffic");
    assert.match(component, /useJSON<Onboarding>\(apiPaths\.onboarding, \[\], \{ schema: onboardingSchema \}\)/);
    assert.doesNotMatch(component, /overviewSchema/);
  });

  it("mounts at the top of the overview in both empty and populated states", () => {
    assert.match(overviewPage, /import \{ OnboardingChecklist \} from "@\/features\/overview\/OnboardingChecklist"/);
    const checklistAt = overviewPage.indexOf("<OnboardingChecklist />");
    const kpiAt = overviewPage.indexOf("<KpiRow");
    assert.ok(checklistAt !== -1, "OverviewPage renders OnboardingChecklist");
    assert.ok(kpiAt !== -1 && checklistAt < kpiAt, "OnboardingChecklist sits above the KPI strip");
    // Nothing about the checklist is gated on the overview's own data/error.
    assert.match(overviewPage, /<PageHeader[\s\S]*<OnboardingChecklist \/>[\s\S]*\{error \?/);
  });

  it("renders loading and load-failure fallbacks inside the panel without blocking the page", () => {
    assert.match(component, /if \(!data\)/);
    assert.match(component, /<SkeletonText lines=\{2\} \/>/);
    assert.match(component, /t\("overview\.onboarding\.loadError"\)/);
    assert.match(component, /t\("overview\.onboarding\.loadErrorDetail"\)/);
    assert.match(component, /t\("common\.retry"\)/);
  });

  it("offers links, progress and a manual collapse persisted per user", () => {
    assert.match(component, /onboardingStepLink\(step\.key, step\.first_trace_id\)/);
    assert.match(component, /t\("overview\.onboarding\.progress", \{ completed, total \}\)/);
    assert.match(component, /aria-expanded=\{!collapsed\}/);
    assert.match(component, /aria-controls=\{bodyId\}/);
    assert.match(component, /readOnboardingCollapsed\(username\)/);
    assert.match(component, /writeOnboardingCollapsed\(username, next\)/);
  });

  it("ships every checklist copy key in both languages", () => {
    const keys = new Set([...component.matchAll(/["'](overview\.onboarding\.[A-Za-z]+)["']/g)].map((match) => match[1]));
    assert.ok(keys.size >= 18, `expected the checklist copy keys, found ${keys.size}`);
    for (const [language, table] of [
      ["en", enLive],
      ["zh-CN", zhLive],
    ]) {
      for (const key of keys) {
        assert.equal(typeof table[key], "string", `${language}/${key} is missing`);
        assert.notEqual(table[key].trim(), "", `${language}/${key} is empty`);
      }
    }
    assert.equal(enLive["overview.onboarding.title"], "Get started");
    assert.equal(zhLive["overview.onboarding.title"], "接入引导");
  });
});
