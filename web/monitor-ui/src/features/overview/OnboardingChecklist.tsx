import { ArrowRight, Check, ChevronDown } from "lucide-react";
import { useEffect, useState } from "react";
import { Link } from "react-router-dom";
import { EmptyState } from "@/components/patterns/empty-state";
import { Panel } from "@/components/patterns/panel";
import { SkeletonText } from "@/components/patterns/skeleton";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { useJSON } from "@/hooks/useJSON";
import { useRefresh } from "@/hooks/useRefresh";
import { apiPaths } from "@/lib/api";
import { type Onboarding, onboardingSchema } from "@/lib/api/schemas";
import { useAuth } from "@/lib/auth";
import { useI18n } from "@/lib/i18n";
import {
  type OnboardingChecklistStep,
  type OnboardingStepKey,
  onboardingChecklistSteps,
  onboardingCollapsedKey,
  onboardingNextStep,
  onboardingProgress,
  onboardingStepLink,
  readOnboardingCompleted,
  writeOnboardingCollapsed,
  writeOnboardingCompleted,
} from "@/lib/onboarding";
import { cn } from "@/lib/utils";

const STEP_COPY: Record<OnboardingStepKey, { title: string; detail: string; action: string }> = {
  channel: {
    title: "overview.onboarding.channelTitle",
    detail: "overview.onboarding.channelDetail",
    action: "overview.onboarding.channelAction",
  },
  token: {
    title: "overview.onboarding.tokenTitle",
    detail: "overview.onboarding.tokenDetail",
    action: "overview.onboarding.tokenAction",
  },
  trace: {
    title: "overview.onboarding.traceTitle",
    detail: "overview.onboarding.traceDetail",
    action: "overview.onboarding.traceAction",
  },
};

/*
 * Read the per-user collapse preference as a tri-state: `true` collapsed,
 * `false` explicitly expanded, `null` when the operator never chose. A plain
 * boolean cannot tell "never chose" from "chose expanded", and the overview
 * auto-collapses a started checklist only in the unset case, so an explicit
 * expansion survives a reload while a first-run checklist stays open. The
 * storage key and its `"true"`/`"false"` values are the model's own.
 */
function readCollapsedPreference(username: string): boolean | null {
  try {
    if (typeof window === "undefined") {
      return null;
    }
    const stored = window.localStorage.getItem(onboardingCollapsedKey(username));
    if (stored === "true") {
      return true;
    }
    if (stored === "false") {
      return false;
    }
    return null;
  } catch {
    return null;
  }
}

/*
 * The Overview's three-step onboarding checklist.
 *
 * It is an independent read (`GET /api/onboarding`) rather than a field on the
 * overview payload, so it never slows the dashboard's own polling and a failure
 * here only replaces this panel (the rest of the overview renders regardless).
 * The checklist is shown in both the empty and populated states: an operator
 * who already worked through one step still sees what remains. Once at least
 * one step is done the checklist folds into a single compact row so the KPI
 * strip and failure detail stay above the fold; a first-run checklist (zero
 * steps done) keeps the full card. A manual collapse/expand choice always wins
 * and is per signed-in user. Once every step is done (or the server reports
 * `completed`) the panel hides itself and records a one-way per-user marker,
 * so a later state regression cannot bring it back. There is no anonymous
 * path; the first user is still created by the CLI.
 */
export function OnboardingChecklist() {
  const { t } = useI18n();
  const { user } = useAuth();
  const refresh = useRefresh();
  const username = user?.username ?? "";
  const { data, error } = useJSON<Onboarding>(apiPaths.onboarding, [], { schema: onboardingSchema });
  const [collapsedPreference, setCollapsedPreference] = useState<boolean | null>(() => readCollapsedPreference(username));
  const [completedHidden, setCompletedHidden] = useState(() => readOnboardingCompleted(username));
  const steps = onboardingChecklistSteps(data?.steps);
  const { completed, total, allDone } = onboardingProgress(steps);
  // A server `completed` flag wins even if the step list lags behind it.
  const completedNow = Boolean(data?.completed) || allDone;

  // The account can resolve after the first mount (or change if the page stays
  // open across a re-login); load that user's own collapse and completion
  // markers.
  useEffect(() => {
    setCollapsedPreference(readCollapsedPreference(username));
    setCompletedHidden(readOnboardingCompleted(username));
  }, [username]);

  // Persist the one-way marker and drop the panel as soon as completion is
  // known, so the header and KPI strip move up without a second render flash.
  useEffect(() => {
    if (!completedNow || completedHidden) {
      return;
    }
    writeOnboardingCompleted(username);
    setCompletedHidden(true);
  }, [completedNow, completedHidden, username]);

  const heading = <h2 className="m-0 text-base font-semibold text-foreground">{t("overview.onboarding.title")}</h2>;

  if (completedHidden || completedNow) {
    return null;
  }

  if (!data) {
    return (
      <Panel className="onboarding-checklist" title={heading}>
        {error ? (
          <EmptyState
            compact
            tone="danger"
            title={t("overview.onboarding.loadError")}
            detail={t("overview.onboarding.loadErrorDetail")}
            action={
              <Button variant="ghost" size="sm" onClick={refresh}>
                {t("common.retry")}
              </Button>
            }
          />
        ) : (
          <SkeletonText lines={2} />
        )}
      </Panel>
    );
  }

  const nextKey = onboardingNextStep(steps);
  const nextStep = steps.find((step) => step.key === nextKey);
  const bodyId = "overview-onboarding-steps";
  // A manual choice always wins; otherwise a started checklist auto-collapses
  // to the single row while a first-run checklist stays the full card.
  const collapsed = collapsedPreference === null ? completed > 0 : collapsedPreference;
  const toggleCollapsed = () => {
    const next = !collapsed;
    setCollapsedPreference(next);
    writeOnboardingCollapsed(username, next);
  };

  const renderStepAction = (step: OnboardingChecklistStep, primary: boolean, className?: string) => {
    const copy = STEP_COPY[step.key];
    const link = onboardingStepLink(step.key, step.first_trace_id);
    const actionKey =
      step.key === "trace" && step.done && (step.first_trace_id ?? "").trim() ? "overview.onboarding.traceDoneAction" : copy.action;
    return (
      <Button asChild size="sm" variant={primary ? "primary" : "ghost"} className={className}>
        <Link to={link}>
          {t(actionKey)}
          <ArrowRight className="size-3.5" aria-hidden="true" />
        </Link>
      </Button>
    );
  };

  if (collapsed) {
    const nextLabel = nextStep ? t("overview.onboarding.nextStep", { title: t(STEP_COPY[nextStep.key].title) }) : "";
    return (
      <section
        className="onboarding-checklist flex min-h-14 items-center justify-between gap-3 rounded-lg border border-border-subtle bg-card px-4"
        aria-label={t("overview.onboarding.title")}
      >
        <div className="flex min-w-0 items-center gap-2">
          <h2 className="m-0 shrink-0 whitespace-nowrap text-sm font-semibold text-foreground">{t("overview.onboarding.title")}</h2>
          <span className="shrink-0 whitespace-nowrap text-xs tabular-nums text-muted-foreground">
            {t("overview.onboarding.progressShort", { completed, total })}
          </span>
          {nextStep ? (
            <>
              <span className="shrink-0 text-xs text-muted-foreground" aria-hidden="true">
                ·
              </span>
              <span className="min-w-0 truncate text-sm text-muted-foreground" title={nextLabel}>
                {nextLabel}
              </span>
            </>
          ) : null}
        </div>
        <div className="flex shrink-0 items-center gap-2">
          {nextStep ? renderStepAction(nextStep, true) : null}
          <Button variant="ghost" size="sm" aria-expanded={false} aria-controls={bodyId} onClick={toggleCollapsed}>
            {t("overview.onboarding.expand")}
            <ChevronDown className="size-3.5 -rotate-90 transition-transform" aria-hidden="true" />
          </Button>
        </div>
      </section>
    );
  }

  return (
    <Panel
      className="onboarding-checklist"
      title={
        <div className="flex flex-wrap items-center gap-2">
          {heading}
          <Badge variant={allDone ? "success" : "default"}>{t("overview.onboarding.progress", { completed, total })}</Badge>
        </div>
      }
      actions={
        <Button variant="ghost" size="sm" aria-expanded={!collapsed} aria-controls={bodyId} onClick={toggleCollapsed}>
          {t("overview.onboarding.collapse")}
          <ChevronDown className="size-3.5 transition-transform" aria-hidden="true" />
        </Button>
      }
    >
      <div id={bodyId} className="onboarding-checklist-body grid gap-2">
        <p className="m-0 text-xs leading-relaxed text-muted-foreground">{t("overview.onboarding.description")}</p>
        <ol className="onboarding-steps m-0 grid list-none gap-2 p-0" aria-label={t("overview.onboarding.stepsLabel")}>
          {steps.map((step, index) => {
            const copy = STEP_COPY[step.key];
            const done = step.done;
            return (
              <li
                key={step.key}
                data-onboarding-step={step.key}
                data-done={done ? "true" : "false"}
                className={cn(
                  "onboarding-step grid min-w-0 items-start gap-3 rounded-lg border border-border-subtle bg-card p-3 min-[720px]:grid-cols-[auto_minmax(0,1fr)_auto] min-[720px]:items-center",
                  done && "bg-success-soft/30",
                )}
              >
                <span
                  className={cn(
                    "inline-grid size-6 shrink-0 place-items-center rounded-pill border text-xs font-semibold tabular-nums",
                    done
                      ? "border-transparent bg-success-soft text-success-strong"
                      : "border-border-subtle bg-secondary text-muted-foreground",
                  )}
                  aria-hidden="true"
                >
                  {done ? <Check className="size-3.5" /> : index + 1}
                </span>
                <div className="grid min-w-0 gap-1">
                  <div className="flex flex-wrap items-center gap-2">
                    <strong className="text-sm font-semibold text-foreground">{t(copy.title)}</strong>
                    <Badge variant={done ? "success" : "default"}>
                      {done ? t("overview.onboarding.done") : t("overview.onboarding.todo")}
                    </Badge>
                  </div>
                  <p className="m-0 text-xs leading-relaxed text-muted-foreground">{t(copy.detail)}</p>
                </div>
                {renderStepAction(step, !done && step.key === nextKey, "justify-self-start min-[720px]:justify-self-end")}
              </li>
            );
          })}
        </ol>
      </div>
    </Panel>
  );
}
