import React from "react";
import { Button } from "../../components/ui/button";
import { Badge } from "../../components/ui/badge";
import { LoadingRegion } from "../../components/ui/states";
import { Panel } from "../../components/ui/surface";
import { useI18n } from "../../lib/i18n";

/*
 * The one-line answer to "is this machine all right?".
 *
 * This is a verdict, not a second copy of the cards: it names each contributing
 * reading and its state, and leaves the numbers to the card that owns them.
 *
 * The important change is the derivation (see ./health.js). The strip used to
 * fill a missing reading in with 0 and could therefore report 正常 while its
 * own header said 数据部分获取失败. Now an unavailable reading contributes
 * unknown, so 正常 needs every contributing reading to be real, and a partial
 * failure lands on 部分未知 with the failing reads named and retried in place.
 */
const VERDICT_TONE = { ok: "success", warn: "warning", bad: "danger", partial: "info" };
const VERDICT_LABEL = {
  ok: "system.healthOk",
  warn: "system.healthWarn",
  bad: "system.healthBad",
  partial: "system.healthUnknown",
};
const METRIC_LABEL = {
  cpu: "system.cpuUsage",
  memory: "system.memory",
  disk: "system.disk",
  process: "system.process",
  queue: "system.tabQueue",
};
const METRIC_STATE_TONE = { ok: "success", warn: "warning", bad: "danger", unknown: "default" };
const METRIC_STATE_LABEL = {
  ok: "system.healthOk",
  warn: "system.healthWarn",
  bad: "system.healthBad",
  unknown: "system.stateUnknown",
};

export function SystemHealthStrip({ health, reads }) {
  const { t } = useI18n();
  const contributing = [reads.host, reads.runtime, reads.queue].filter(Boolean);
  const pending = contributing.some((read) => read.loading && !read.data);
  const failed = contributing.filter((read) => read.error);
  const unknown = health.metrics.filter((metric) => metric.severity === "unknown").map((metric) => t(METRIC_LABEL[metric.key]));

  const retryAll = () => {
    for (const read of contributing) {
      read.retry?.();
    }
  };

  return (
    <Panel
      className="mb-4"
      header={
        <span className="flex items-center gap-2">
          {t("system.health")}
          <Badge tone={pending ? "default" : VERDICT_TONE[health.severity] || "default"} dot>
            {pending ? t("common.loading") : t(VERDICT_LABEL[health.severity] || "system.stateUnknown")}
          </Badge>
        </span>
      }
    >
      {pending ? (
        <LoadingRegion label={t("system.health")} rows={1} columns={5} rowHeight={28} className="p-0" />
      ) : (
        <div className="flex flex-col gap-2">
          <ul aria-label={t("system.health")} className="flex flex-wrap items-center gap-x-4 gap-y-2">
            {health.metrics.map((metric) => (
              <li key={metric.key} className="flex items-center gap-1.5">
                <span className="text-xs text-muted-foreground">{t(METRIC_LABEL[metric.key])}</span>
                <Badge tone={METRIC_STATE_TONE[metric.severity] || "default"} dot>
                  {t(METRIC_STATE_LABEL[metric.severity] || "system.stateUnknown")}
                </Badge>
              </li>
            ))}
          </ul>
          {health.partial ? (
            <p className="text-xs text-muted-foreground">
              {t("system.healthUnknownDetail", { metrics: unknown.join(t("system.metricListSeparator")) })}
            </p>
          ) : null}
          {failed.length ? (
            <div className="flex flex-wrap items-center gap-2">
              <p className="text-xs text-danger">{t("system.healthFailureDetail")}</p>
              <Button variant="ghost" size="sm" onClick={retryAll}>
                {t("system.retry")}
              </Button>
            </div>
          ) : null}
        </div>
      )}
    </Panel>
  );
}
