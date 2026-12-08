import React, { useCallback, useEffect, useState } from "react";
import { Sparkles, X } from "lucide-react";
import { Button } from "../../components/ui/button";
import { Badge } from "../../components/ui/badge";
import { Dialog, DialogClose, DialogContent, DialogFooter, DialogHeader, DialogTitle } from "../../components/ui/dialog";
import { ErrorRegion, EmptyRegion } from "../../components/ui/states";
import { apiPaths, requestJSON } from "../../lib/api";
import { useI18n } from "../../lib/i18n";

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
export function UpdateCheckDialog({ about, onClose }) {
  const { t } = useI18n();
  const [state, setState] = useState({ status: "loading", result: null, error: "" });

  const check = useCallback(async () => {
    setState({ status: "loading", result: null, error: "" });
    try {
      const result = await requestJSON(apiPaths.versionLatest);
      setState({ status: "done", result, error: "" });
    } catch (error) {
      setState({ status: "failed", result: null, error: error?.message || String(error) });
    }
  }, []);

  useEffect(() => {
    check();
  }, [check]);

  const result = state.result;
  const retryable =
    state.status === "failed" ||
    (state.status === "done" && result && ["unavailable", "unknown"].includes(result.status));

  return (
    <Dialog open onOpenChange={(next) => (next ? undefined : onClose())}>
      <DialogContent className="w-[min(560px,94vw)]" aria-describedby={undefined}>
        <DialogHeader>
          <div>
            <p className="m-0 text-label font-semibold tracking-[0.08em] text-faint uppercase">{about?.name || "Trajecta"}</p>
            <DialogTitle>{t("about.update.title")}</DialogTitle>
          </div>
          <DialogClose asChild>
            <Button variant="default" size="icon" type="button" aria-label={t("common.close")}>
              <X size={14} aria-hidden="true" />
            </Button>
          </DialogClose>
        </DialogHeader>

        <div className="flex flex-col gap-3" aria-live="polite">
          {state.status === "failed" ? (
            <ErrorRegion title={t("about.update.monitorFailed")} detail={state.error} compact />
          ) : null}

          {state.status === "done" && result ? <UpdateStatus result={result} about={about} /> : null}

          {state.status === "loading" || (state.status === "done" && result) ? (
            <dl className="m-0 grid grid-cols-[minmax(0,7rem)_minmax(0,1fr)] items-baseline gap-x-4 gap-y-2">
              <dt className="text-label font-semibold tracking-[0.08em] text-faint uppercase">{t("about.update.current")}</dt>
              <dd className="m-0 font-mono text-sm text-foreground">{result?.current_version || about?.version || t("about.versionUnknown")}</dd>
              <dt className="text-label font-semibold tracking-[0.08em] text-faint uppercase">{t("about.update.latest")}</dt>
              <dd className="m-0 font-mono text-sm text-foreground">{result ? result.latest_version || "—" : t("about.update.checking")}</dd>
            </dl>
          ) : null}
        </div>

        <DialogFooter>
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

function UpdateStatus({ result, about }) {
  const { t } = useI18n();

  if (result.status === "update_available") {
    return (
      <p className="m-0 flex items-center gap-2 text-sm font-medium text-foreground">
        <Sparkles size={16} aria-hidden="true" className="text-brand" />
        {t("about.update.available", { version: result.latest_version || "" })}
      </p>
    );
  }

  if (result.status === "up_to_date") {
    return <Badge tone="success">{t("about.update.upToDate")}</Badge>;
  }

  if (result.status === "no_release") {
    return (
      <EmptyRegion
        title={t("about.update.noRelease")}
        detail={t("about.update.noReleaseDetail")}
        compact
        action={
          about?.releases_url ? (
            <Button asChild variant="ghost" size="sm">
              <a href={about.releases_url} target="_blank" rel="noreferrer">{t("about.releases")}</a>
            </Button>
          ) : null
        }
      />
    );
  }

  if (result.status === "unknown") {
    return (
      <div className="flex flex-col gap-1">
        <p className="m-0 text-sm text-foreground">{t("about.update.unknown")}</p>
        {result.error ? <p className="m-0 font-mono text-xs text-muted-foreground">{result.error}</p> : null}
      </div>
    );
  }

  return (
    <div className="flex flex-col gap-1">
      <Badge tone={result.status === "disabled" ? "default" : "warning"}>
        {result.status === "disabled" ? t("about.update.disabled") : t("about.update.unavailable")}
      </Badge>
      <p className="m-0 text-xs leading-relaxed text-muted-foreground">
        {result.status === "disabled" ? t("about.update.disabledDetail") : result.error || ""}
      </p>
    </div>
  );
}
