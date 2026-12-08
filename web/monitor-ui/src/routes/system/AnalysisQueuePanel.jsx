import React, { useEffect, useState } from "react";
import { Badge } from "../../components/ui/badge";
import { Button } from "../../components/ui/button";
import { FormField } from "../../components/ui/form-field";
import { Input } from "../../components/ui/input";
import { MetricTile } from "../../components/ui/metric-tile";
import { SheetSection, SheetSectionTitle } from "../../components/ui/sheet";
import { Switch } from "../../components/ui/switch";
import { apiPaths, patchJSON, postJSON } from "../../lib/api";
import { useI18n } from "../../lib/i18n";
import { formatDateTime, formatRawNumber } from "../../lib/monitor";
import { useWriteMutation } from "../../lib/mutations";
import { formatCount } from "./format";

/**
 * 分析队列 detail: the two parse lanes, one policy.
 *
 * Fresh traffic (the trace the proxy just recorded) and the historical sweep
 * (re-deriving project attribution for old cassettes) have different urgency
 * and different volume, so they are claimed separately and paced separately.
 * The values live in `app_settings`, not YAML, because the right rate depends on
 * the deployment's disk and database headroom right now; a save reaches the
 * running worker before the response lands.
 *
 * This is the card's sheet body. The dashboard card shows the two depths; the
 * form that changes them lives here and nowhere else.
 */
export function AnalysisQueuePanel({ read }) {
  const { t } = useI18n();
  const view = read?.data;
  const [form, setForm] = useState(() => formFromPayload(view));

  // A save invalidates the read; the refreshed payload is what the form shows.
  // Re-seeding only on the payload's identity keeps in-progress edits from being
  // overwritten by an unrelated re-render.
  useEffect(() => {
    if (read?.data) {
      setForm(formFromPayload(read.data));
    }
  }, [read?.data]);

  const update = (key, value) => setForm((current) => ({ ...current, [key]: value }));
  const save = useWriteMutation({
    mutationFn: () => patchJSON(apiPaths.settingsAnalysisQueue, payloadFromForm(form)),
    success: "system.queueSaved",
    error: "system.queueSaveFailed",
    invalidate: [["GET", apiPaths.settingsAnalysisQueue]],
  });
  const resetBackfill = useWriteMutation({
    mutationFn: () => postJSON(apiPaths.analysisQueueResetBackfill, {}),
    success: "system.queueResetDone",
    error: "system.queueSaveFailed",
    invalidate: [["GET", apiPaths.settingsAnalysisQueue]],
  });

  const depth = view?.queue || {};
  const backfill = view?.backfill || {};
  const completed = Boolean(backfill.completed_at);
  const cursorAt = backfill.project_through || backfill.completed_at;
  const busy = save.isPending || resetBackfill.isPending;

  return (
    <>
      <SheetSection>
        <div className="mb-3 flex flex-wrap items-center gap-2">
          {view?.runtime_attached ? (
            <Badge tone="success" dot>
              {t("system.queueAttached")}
            </Badge>
          ) : (
            <Badge tone="warning" dot>
              {t("system.queueDetached")}
            </Badge>
          )}
          {completed ? <Badge tone="accent">{t("system.queueBackfillComplete")}</Badge> : null}
        </div>
        <div className="grid grid-cols-2 gap-3 xl:grid-cols-5">
          <MetricTile
            label={t("system.queueFreshQueued")}
            value={formatRawNumber(depth.fresh_queued || 0)}
            detail={t("system.queueRunningDetail", { count: formatRawNumber(depth.fresh_running || 0) })}
          />
          <MetricTile
            label={t("system.queueBackfillQueued")}
            value={formatRawNumber(depth.backfill_queued || 0)}
            detail={t("system.queueRunningDetail", { count: formatRawNumber(depth.backfill_running || 0) })}
          />
          <MetricTile label={t("system.queueRunning")} value={formatRawNumber(depth.running || 0)} />
          <MetricTile
            label={t("system.queueFailed")}
            value={formatRawNumber(depth.failed || 0)}
            tone={Number(depth.failed || 0) > 0 ? "danger" : "default"}
          />
          <MetricTile label={t("system.queueAttributed")} value={formatRawNumber(depth.attributed || 0)} />
        </div>
        <p className="mt-3 text-xs text-muted-foreground">
          {cursorAt
            ? t(completed ? "system.queueCursorComplete" : "system.queueCursor", { time: formatDateTime(cursorAt) })
            : t("system.queueCursorIdle")}
        </p>
      </SheetSection>

      <SheetSection>
        <SheetSectionTitle>{t("system.queueFreshSection")}</SheetSectionTitle>
        <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-3">
          <FormField label={t("system.queueBatchSize")} hint={t("system.queueBatchSizeHint")}>
            <Input
              className="w-full"
              type="number"
              min="1"
              max="500"
              value={form.parse_batch_size}
              onChange={(event) => update("parse_batch_size", event.target.value)}
              disabled={busy}
            />
          </FormField>
          <FormField label={t("system.queueInterval")} hint={t("system.queueIntervalHint")}>
            <Input
              className="w-full"
              type="number"
              min="200"
              step="100"
              value={form.parse_interval_ms}
              onChange={(event) => update("parse_interval_ms", event.target.value)}
              disabled={busy}
            />
          </FormField>
          <FormField label={t("system.queueMaxAttempts")} hint={t("system.queueMaxAttemptsHint")}>
            <Input
              className="w-full"
              type="number"
              min="1"
              max="20"
              value={form.parse_max_attempts}
              onChange={(event) => update("parse_max_attempts", event.target.value)}
              disabled={busy}
            />
          </FormField>
        </div>
      </SheetSection>

      <SheetSection>
        <SheetSectionTitle>{t("system.queueBackfillSection")}</SheetSectionTitle>
        <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-3">
          <FormField label={t("system.queueBackfillEnabled")} className="sm:col-span-2 xl:col-span-3">
            <Switch
              checked={form.backfill_enabled}
              onCheckedChange={(checked) => update("backfill_enabled", checked)}
              aria-label={t("system.queueBackfillEnabled")}
              disabled={busy}
            />
          </FormField>
          <FormField label={t("system.queueBackfillBatchSize")}>
            <Input
              className="w-full"
              type="number"
              min="1"
              max="200"
              value={form.backfill_batch_size}
              onChange={(event) => update("backfill_batch_size", event.target.value)}
              disabled={busy}
            />
          </FormField>
          <FormField label={t("system.queueBackfillInterval")}>
            <Input
              className="w-full"
              type="number"
              min="200"
              step="100"
              value={form.backfill_interval_ms}
              onChange={(event) => update("backfill_interval_ms", event.target.value)}
              disabled={busy}
            />
          </FormField>
          <FormField label={t("system.queueBackfillChunk")} hint={t("system.queueBackfillChunkHint")}>
            <Input
              className="w-full"
              type="number"
              min="1"
              max="5000"
              value={form.backfill_chunk_size}
              onChange={(event) => update("backfill_chunk_size", event.target.value)}
              disabled={busy}
            />
          </FormField>
          <FormField label={t("system.queueBackfillWatermark")} hint={t("system.queueBackfillWatermarkHint")}>
            <Input
              className="w-full"
              type="number"
              min="1"
              max="10000"
              value={form.backfill_low_watermark}
              onChange={(event) => update("backfill_low_watermark", event.target.value)}
              disabled={busy}
            />
          </FormField>
          <FormField label={t("system.queueBackfillScope")} hint={t("system.queueBackfillScopeHint")}>
            <select
              className="h-8 w-full rounded-md border border-border bg-input px-2 font-sans text-sm text-foreground outline-none focus-visible:ring-2 focus-visible:ring-ring"
              value={form.backfill_scope}
              onChange={(event) => update("backfill_scope", event.target.value)}
              disabled={busy}
            >
              <option value="declarers">{t("system.queueScopeDeclarers")}</option>
              <option value="all">{t("system.queueScopeAll")}</option>
            </select>
          </FormField>
        </div>
      </SheetSection>

      <SheetSection>
        <SheetSectionTitle>{t("system.queueAnalysisSection")}</SheetSectionTitle>
        <div className="grid gap-3 sm:grid-cols-2">
          <FormField label={t("system.queueAnalysisBatchSize")}>
            <Input
              className="w-full"
              type="number"
              min="1"
              max="500"
              value={form.analysis_batch_size}
              onChange={(event) => update("analysis_batch_size", event.target.value)}
              disabled={busy}
            />
          </FormField>
          <FormField label={t("system.queueAnalysisInterval")}>
            <Input
              className="w-full"
              type="number"
              min="200"
              step="100"
              value={form.analysis_interval_ms}
              onChange={(event) => update("analysis_interval_ms", event.target.value)}
              disabled={busy}
            />
          </FormField>
        </div>
      </SheetSection>

      <SheetSection>
        <div className="flex flex-wrap items-center gap-2">
          <Button variant="primary" type="button" disabled={busy} onClick={() => save.mutate()}>
            {t("common.save")}
          </Button>
          <Button
            variant="ghost"
            type="button"
            disabled={busy}
            onClick={() => {
              if (window.confirm(t("system.queueResetConfirm"))) {
                resetBackfill.mutate();
              }
            }}
          >
            {t("system.queueResetBackfill")}
          </Button>
          {busy ? <span className="text-xs text-faint">{t("common.saving")}</span> : null}
        </div>
        <p className="mt-3 text-xs text-faint">{t("system.queueScope")}</p>
      </SheetSection>
    </>
  );
}

function formFromPayload(payload) {
  return {
    parse_batch_size: payload?.parse_batch_size ?? 10,
    parse_interval_ms: payload?.parse_interval_ms ?? 5000,
    parse_max_attempts: payload?.parse_max_attempts ?? 3,
    backfill_enabled: Boolean(payload?.backfill_enabled),
    backfill_batch_size: payload?.backfill_batch_size ?? 2,
    backfill_interval_ms: payload?.backfill_interval_ms ?? 5000,
    backfill_chunk_size: payload?.backfill_chunk_size ?? 1000,
    backfill_low_watermark: payload?.backfill_low_watermark ?? 200,
    backfill_scope: payload?.backfill_scope === "all" ? "all" : "declarers",
    analysis_batch_size: payload?.analysis_batch_size ?? 5,
    analysis_interval_ms: payload?.analysis_interval_ms ?? 5000,
  };
}

function payloadFromForm(form) {
  return {
    parse_batch_size: Number(form.parse_batch_size),
    parse_interval_ms: Number(form.parse_interval_ms),
    parse_max_attempts: Number(form.parse_max_attempts),
    backfill_enabled: form.backfill_enabled,
    backfill_batch_size: Number(form.backfill_batch_size),
    backfill_interval_ms: Number(form.backfill_interval_ms),
    backfill_chunk_size: Number(form.backfill_chunk_size),
    backfill_low_watermark: Number(form.backfill_low_watermark),
    backfill_scope: form.backfill_scope === "all" ? "all" : "declarers",
    analysis_batch_size: Number(form.analysis_batch_size),
    analysis_interval_ms: Number(form.analysis_interval_ms),
  };
}
