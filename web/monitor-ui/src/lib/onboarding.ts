/*
 * The Overview onboarding checklist model: canonical step order, step links,
 * progress counting and the per-user localStorage key for the manual collapse
 * state. Kept as pure helpers so node unit tests can pin the rules without a
 * browser.
 */

export const ONBOARDING_STEP_KEYS = ["channel", "token", "trace"] as const;
export type OnboardingStepKey = (typeof ONBOARDING_STEP_KEYS)[number];

export type OnboardingChecklistStep = {
  key: OnboardingStepKey;
  done: boolean;
  first_trace_id?: string;
};

type OnboardingStepInput = {
  key: string;
  done?: boolean;
  first_trace_id?: string;
};

const COLLAPSED_STORAGE_PREFIX = "trajecta.monitor.onboarding.collapsed";
const COMPLETED_STORAGE_PREFIX = "trajecta.monitor.onboarding.completed";

/**
 * The per-user key for the manual collapse preference.
 *
 * The username is part of the key so two accounts sharing a browser never
 * inherit each other's collapsed state. Auth normalizes usernames to lower
 * case; the console does the same here, and the encoded value keeps arbitrary
 * usernames safe inside a storage key.
 */
export function onboardingCollapsedKey(username?: string | null): string {
  const normalized = (username ?? "").trim().toLowerCase();
  return `${COLLAPSED_STORAGE_PREFIX}.${encodeURIComponent(normalized || "local")}`;
}

/**
 * The per-user key for the one-way completed marker.
 *
 * Once the checklist completes, the marker stays set so a later state
 * regression (or a browser reload) cannot bring the finished checklist back.
 * It is per account for the same reason the collapse preference is.
 */
export function onboardingCompletedKey(username?: string | null): string {
  const normalized = (username ?? "").trim().toLowerCase();
  return `${COMPLETED_STORAGE_PREFIX}.${encodeURIComponent(normalized || "local")}`;
}

/**
 * Fill the three canonical steps in order from whatever the API answered.
 * Missing entries default to not done, so the checklist still renders a
 * complete three-step list when the backend sends a partial payload.
 */
export function onboardingChecklistSteps(steps?: readonly OnboardingStepInput[] | null): OnboardingChecklistStep[] {
  const byKey = new Map<string, OnboardingStepInput>();
  for (const step of steps ?? []) {
    if (step && typeof step.key === "string") {
      byKey.set(step.key, step);
    }
  }
  return ONBOARDING_STEP_KEYS.map((key) => {
    const source = byKey.get(key);
    return {
      key,
      done: source?.done === true,
      first_trace_id: source?.first_trace_id,
    };
  });
}

/** Count completed steps and whether all three are done. */
export function onboardingProgress(steps: readonly { done: boolean }[]): { completed: number; total: number; allDone: boolean } {
  const completed = steps.filter((step) => step.done).length;
  return { completed, total: steps.length, allDone: steps.length > 0 && completed === steps.length };
}

/**
 * The destination for one step.
 *
 * The trace step opens the first recorded trace once one exists and falls back
 * to the traffic list while the step is still pending (or when the trace id is
 * missing, so the link never becomes `/traces/`).
 */
export function onboardingStepLink(key: OnboardingStepKey, firstTraceId?: string | null): string {
  switch (key) {
    case "channel":
      return "/channels";
    case "token":
      return "/connect?tab=tokens";
    case "trace": {
      const traceId = (firstTraceId ?? "").trim();
      return traceId ? `/traces/${encodeURIComponent(traceId)}` : "/traces";
    }
  }
}

/** The next unfinished step, or "" when every step is done. */
export function onboardingNextStep(steps: readonly { key: string; done: boolean }[]): string {
  return steps.find((step) => !step.done)?.key ?? "";
}

/** Read the collapsed flag for `username`; storage failures leave it expanded. */
export function readOnboardingCollapsed(username?: string | null): boolean {
  try {
    if (typeof window === "undefined") {
      return false;
    }
    return window.localStorage.getItem(onboardingCollapsedKey(username)) === "true";
  } catch {
    return false;
  }
}

/** Persist the collapsed flag for `username`; blocked storage is ignored. */
export function writeOnboardingCollapsed(username: string | null | undefined, collapsed: boolean): void {
  try {
    if (typeof window === "undefined") {
      return;
    }
    window.localStorage.setItem(onboardingCollapsedKey(username), collapsed ? "true" : "false");
  } catch {
    // Private windows and a full quota keep the current mount working.
  }
}

/** Read the one-way completed marker; a blocked storage reads as not completed. */
export function readOnboardingCompleted(username?: string | null): boolean {
  try {
    if (typeof window === "undefined") {
      return false;
    }
    return window.localStorage.getItem(onboardingCompletedKey(username)) === "true";
  } catch {
    return false;
  }
}

/** Persist the one-way completed marker for `username`; it is never cleared. */
export function writeOnboardingCompleted(username: string | null | undefined): void {
  try {
    if (typeof window === "undefined") {
      return;
    }
    window.localStorage.setItem(onboardingCompletedKey(username), "true");
  } catch {
    // Blocked storage only loses the persistent marker; the completed read
    // still hides the checklist for this mount.
  }
}
