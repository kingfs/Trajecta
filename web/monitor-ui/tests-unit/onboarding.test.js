import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { describe, it } from "node:test";

import { apiPaths } from "../src/lib/api.ts";
import {
  ONBOARDING_STEP_KEYS,
  onboardingChecklistSteps,
  onboardingCollapsedKey,
  onboardingCompletedKey,
  onboardingNextStep,
  onboardingProgress,
  onboardingStepLink,
  readOnboardingCollapsed,
  readOnboardingCompleted,
  writeOnboardingCollapsed,
  writeOnboardingCompleted,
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

  it("scopes the one-way completed marker to the signed-in username", () => {
    assert.match(onboardingCompletedKey("admin"), /^trajecta\.monitor\.onboarding\.completed\.admin$/);
    assert.notEqual(onboardingCompletedKey("admin"), onboardingCompletedKey("other"));
    assert.equal(onboardingCompletedKey("Admin"), onboardingCompletedKey("admin"));
    assert.equal(onboardingCompletedKey(""), onboardingCompletedKey(null));
    assert.equal(onboardingCompletedKey("a b@c"), "trajecta.monitor.onboarding.completed.a%20b%40c");
  });

  it("persists the completed marker one way per user and tolerates blocked storage", () => {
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
      assert.equal(readOnboardingCompleted("admin"), false);
      writeOnboardingCompleted("admin");
      assert.equal(readOnboardingCompleted("admin"), true);
      assert.equal(readOnboardingCompleted("other"), false);
      assert.equal(storage.get(onboardingCompletedKey("admin")), "true");

      // One-way: writing again keeps the marker, and an incomplete checklist
      // never clears it.
      writeOnboardingCompleted("admin");
      assert.equal(readOnboardingCompleted("admin"), true);
      assert.equal(storage.get(onboardingCompletedKey("admin")), "true");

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
      assert.equal(readOnboardingCompleted("admin"), false);
      assert.doesNotThrow(() => writeOnboardingCompleted("admin"));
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
    assert.match(component, /readCollapsedPreference\(username\)/);
    assert.match(component, /writeOnboardingCollapsed\(username, next\)/);
  });

  it("collapses to a single row once a step is done and keeps a first-run card", () => {
    // Unset preference: a started checklist auto-collapses, a first-run one stays open.
    assert.match(component, /const collapsed = collapsedPreference === null \? completed > 0 : collapsedPreference;/);
    // The compact row is one 56px line with the shared card surface.
    assert.match(
      component,
      /className="onboarding-checklist flex min-h-14 items-center justify-between gap-3 rounded-lg border border-border-subtle bg-card px-4"/,
    );
    // Long copy truncates on one line and keeps the full text in `title`.
    assert.match(component, /className="min-w-0 truncate text-sm text-muted-foreground" title=\{nextLabel\}/);
    assert.match(component, /t\("overview\.onboarding\.nextStep", \{ title: t\(STEP_COPY\[nextStep\.key\]\.title\) \}\)/);
    // The next step's existing jump button and the expand control stay in the row.
    assert.match(component, /renderStepAction\(nextStep, true\)/);
    assert.match(component, /t\("overview\.onboarding\.expand"\)/);
    // A manual collapse still enters the compact row and persists per user.
    assert.match(component, /const next = !collapsed;\s*setCollapsedPreference\(next\);\s*writeOnboardingCollapsed\(username, next\);/);
  });

  it("hides once completed and records a one-way per-user completed marker", () => {
    // Completed is derived from either the server's `completed` flag or the
    // three steps themselves, so a partial fixture still hides when all done.
    assert.match(component, /const completedNow = Boolean\(data\?\.completed\) \|\| allDone;/);
    assert.match(component, /readOnboardingCompleted\(username\)/);
    assert.match(component, /writeOnboardingCompleted\(username\)/);
    assert.match(component, /if \(completedHidden \|\| completedNow\) \{\s*return null;\s*\}/);
    // The completed marker is checked before the loading fallback, so a
    // returning user never sees the panel flash before their own marker wins.
    const hiddenAt = component.indexOf("if (completedHidden || completedNow)");
    const loadingAt = component.indexOf("if (!data)");
    assert.ok(hiddenAt !== -1 && loadingAt !== -1 && hiddenAt < loadingAt, "completion hides before the loading panel");
    // The completion effect writes the marker; unrelated renders do not clear it.
    assert.match(component, /writeOnboardingCompleted\(username\);\s*setCompletedHidden\(true\);/);
    assert.doesNotMatch(component, /removeItem\(|onboardingCompletedKey/);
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
    assert.equal(enLive["overview.onboarding.nextStep"], "Next: {title}");
    assert.equal(zhLive["overview.onboarding.nextStep"], "下一步：{title}");
    assert.equal(enLive["overview.onboarding.progressShort"], "{completed}/{total}");
    assert.equal(zhLive["overview.onboarding.progressShort"], "{completed}/{total}");
  });
});
