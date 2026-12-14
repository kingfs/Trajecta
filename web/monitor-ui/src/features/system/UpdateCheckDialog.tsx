import { Sparkles } from "lucide-react";
import { useCallback, useEffect, useState } from "react";
import { EmptyState } from "@/components/patterns/empty-state";
import { Button } from "@/components/ui/button";
import { Dialog, DialogClose, DialogContent, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { apiPaths, requestJSON } from "@/lib/api";
import type { About } from "@/lib/api/schemas";
import { useI18n } from "@/lib/i18n";
import { cn } from "@/lib/utils";
import { SystemFact } from "@/routes/system/format";

/*
 * 检查新版本: one button in the hero, one dialog with the answer.
 *
 * The check used to be a card of its own, below the hero, which repeated the
 * running version and then printed the release result in the same shape. That
 * made the page say the build number twice before it said anything a reader
 * came for. The result now lives in the dialog the button opens: the running
 * version and the newest release, and nothing else.
 *
 * It is still a click rather than a read-on-mount. A Monitor is often deployed
 * where nothing may call out, and a page that silently requests the GitHub
 * release feed every time it is opened spends the deployment's network budget
 * and its operator's trust. Pressing the button is the consent.
 *
 * Every outcome is one shape. The endpoint answers 200 with a status even when
 * the lookup failed, so "up to date", "newer", "no release yet", "not
 * comparable", "turned off" and "unreachable" all render here; a thrown error
 * means the Monitor itself did not answer, which is a different sentence.
 */
type UpdateCheckResult = {
  status: string;
  current_version?: string;
  latest_version?: string;
  error?: string;
};

type CheckState = {
  status: "loading" | "done" | "failed";
  result: UpdateCheckResult | null;
  error: string;
};

/*
 * The release-check dialog and its three result shapes, in utilities. The
 * legacy class tokens stay: `about-update-headline` is the hook the smoke suite
 * uses to tell "up to date" from "newer", and the width used to come from the
 * page sheet. The entity grid keeps its `auto-fit` behaviour because two facts
 * side by side is the whole point of the card.
 */
const UPPER_LABEL = "m-0 text-label font-semibold uppercase tracking-[0.08em] text-faint";
const MUTED = "m-0 text-xs leading-relaxed text-muted-foreground";
const DIALOG =
  "flex max-h-[86vh] w-[480px] max-w-[92vw] flex-col gap-4 overflow-y-auto rounded-xl border border-border-subtle bg-card p-5 text-foreground shadow-lg";
const DIALOG_HEAD = "mb-0 flex flex-wrap items-start justify-between gap-3";
const DIALOG_FOOT = "mt-0 flex flex-wrap items-center justify-end gap-2";
const BODY = "about-update-body flex flex-col gap-3";
const HEADLINE = "about-update-headline m-0 flex items-center gap-2 text-base font-medium text-foreground";
const FACTS = "system-kv about-update-facts grid grid-cols-[repeat(auto-fit,minmax(10rem,1fr))] gap-x-4 gap-y-2";

export function UpdateCheckDialog({ about, onClose }: { about?: About; onClose: () => void }) {
  const { t } = useI18n();
  const [state, setState] = useState<CheckState>({ status: "loading", result: null, error: "" });

  const check = useCallback(async () => {
    setState({ status: "loading", result: null, error: "" });
    try {
      const result = (await requestJSON(apiPaths.versionLatest)) as UpdateCheckResult;
      setState({ status: "done", result, error: "" });
    } catch (error) {
      setState({ status: "failed", result: null, error: error instanceof Error ? error.message : String(error) });
    }
  }, []);

  useEffect(() => {
    check();
  }, [check]);

  const result = state.result;
  const retryable = state.status === "failed" || (state.status === "done" && result && ["unavailable", "unknown"].includes(result.status));

  return (
    <Dialog open onOpenChange={(next) => (next ? undefined : onClose())}>
      <DialogContent className={cn(DIALOG, "about-update-modal")} aria-describedby={undefined}>
        <DialogHeader className={DIALOG_HEAD}>
          <div>
            <p className={`${UPPER_LABEL} eyebrow`}>{about?.name || "Trajecta"}</p>
            <DialogTitle>{t("about.update.title")}</DialogTitle>
          </div>
          <DialogClose asChild>
            <Button variant="default" size="icon" type="button" aria-label={t("common.close")}>
              x
            </Button>
          </DialogClose>
        </DialogHeader>

        <div className={BODY} aria-live="polite">
          {state.status === "failed" ? <EmptyState tone="danger" title={t("about.update.monitorFailed")} detail={state.error} /> : null}

          {state.status === "done" && result ? <UpdateStatus result={result} about={about} /> : null}

          {state.status === "loading" || (state.status === "done" && result) ? (
            <div className={FACTS}>
              <SystemFact
                label={t("about.update.current")}
                value={result?.current_version || about?.version || t("about.versionUnknown")}
              />
              <SystemFact label={t("about.update.latest")} value={result ? result.latest_version || "—" : t("about.update.checking")} />
            </div>
          ) : null}
        </div>

        <DialogFooter className={DIALOG_FOOT}>
          {retryable ? (
            <Button variant="default" type="button" onClick={check}>
              {t("about.update.retry")}
            </Button>
          ) : null}
          <Button variant="ghost" type="button" onClick={onClose}>
            {t("common.close")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function UpdateStatus({ result, about }: { result: UpdateCheckResult; about?: About }) {
  const { t } = useI18n();

  if (result.status === "update_available") {
    return (
      <p className={HEADLINE}>
        <Sparkles size={16} aria-hidden="true" className="shrink-0 text-brand" />
        {t("about.update.available", { version: result.latest_version || "" })}
      </p>
    );
  }

  if (result.status === "up_to_date") {
    return <p className={`${HEADLINE} about-update-headline-ok text-success`}>{t("about.update.upToDate")}</p>;
  }

  if (result.status === "no_release") {
    return (
      <EmptyState
        title={t("about.update.noRelease")}
        detail={t("about.update.noReleaseDetail")}
        action={
          about?.releases_url ? (
            <a href={about.releases_url} target="_blank" rel="noreferrer">
              {t("about.releases")}
            </a>
          ) : null
        }
      />
    );
  }

  if (result.status === "unknown") {
    return (
      <>
        <p className={HEADLINE}>{t("about.update.unknown")}</p>
        {result.error ? <p className={`${MUTED} system-note`}>{result.error}</p> : null}
      </>
    );
  }

  return (
    <EmptyState
      title={result.status === "disabled" ? t("about.update.disabled") : t("about.update.unavailable")}
      detail={result.status === "disabled" ? t("about.update.disabledDetail") : result.error || ""}
    />
  );
}
