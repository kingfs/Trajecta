import { useEffect, useState } from "react";
import { InlineTag } from "@/components/patterns/badges";
import { useConfirm } from "@/components/patterns/confirm-dialog";
import { EmptyState } from "@/components/patterns/empty-state";
import { Stat, StatStrip } from "@/components/patterns/stat-strip";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Switch } from "@/components/ui/switch";
import { apiPaths, patchJSON, postJSON, requestJSON } from "@/lib/api";
import { type SettingsWriteInput, settingsWriteInputSchema } from "@/lib/api/writeSchemas";
import { useI18n } from "@/lib/i18n";
import { formatDateTime, formatRawNumber } from "@/lib/monitor";
import { useWriteMutation } from "@/lib/mutations";
import { SystemPanel } from "./format";

/**
 * The parse queue: two lanes, one policy.
 *
 * Fresh traffic (the trace the proxy just recorded) and the historical sweep
 * (re-deriving project attribution for old cassettes) have different urgency
 * and different volume, so they are claimed separately and paced separately.
 * Nothing here is a one-shot job: the sweep tops its own queue up while it walks
 * backwards through recorded_at, and stops on its own at the oldest trace.
 *
 * The values are stored in `app_settings`, not YAML, because the right rate
 * depends on the deployment's disk and database headroom right now. A save
 * reaches the running worker before the response lands, so slowing a sweep down
 * does not need a restart.
 */
type QueueDepth = {
  fresh_queued?: number;
  fresh_running?: number;
  backfill_queued?: number;
  backfill_running?: number;
  running?: number;
  failed?: number;
  attributed?: number;
};

type QueueBackfill = {
  project_through?: string;
  completed_at?: string | null;
};

type QueueView = {
  runtime_attached?: boolean;
  parse_batch_size?: number;
  parse_interval_ms?: number;
  parse_max_attempts?: number;
  backfill_enabled?: boolean;
  backfill_batch_size?: number;
  backfill_interval_ms?: number;
  backfill_chunk_size?: number;
  backfill_low_watermark?: number;
  backfill_scope?: string;
  analysis_batch_size?: number;
  analysis_interval_ms?: number;
  queue?: QueueDepth;
  backfill?: QueueBackfill;
};

type QueueForm = {
  parse_batch_size: number | string;
  parse_interval_ms: number | string;
  parse_max_attempts: number | string;
  backfill_enabled: boolean;
  backfill_batch_size: number | string;
  backfill_interval_ms: number | string;
  backfill_chunk_size: number | string;
  backfill_low_watermark: number | string;
  backfill_scope: "all" | "declarers";
  analysis_batch_size: number | string;
  analysis_interval_ms: number | string;
};

// The policy form stacks the fresh lane (three equal columns on wide screens),
// the historical lane and the reanalysis lane (two columns), falling back to
// one column on narrow screens. The legacy `provider-form` tokens stay for the
// smoke suite, and the utilities beside them are what draws the fields once the
// legacy sheet is gone.
const FORM = "provider-form provider-form-modal flex flex-col gap-4";
const FRESH_GRID = "grid grid-cols-1 gap-4 sm:grid-cols-2 xl:grid-cols-3";
// Both lanes use the same field grid: a lane that takes three columns beside a
// lane that takes two reads as two different forms.
const GRID = "grid grid-cols-1 gap-4 sm:grid-cols-2 xl:grid-cols-3";
const FIELD = "grid gap-2 font-sans text-xs leading-[1.4] text-muted-foreground";
const CHECK = "provider-form-check provider-form-wide col-span-full flex min-h-10 items-center gap-2 text-xs text-muted-foreground";
// The action row is pinned to the bottom of the viewport so Save stays reachable
// without scrolling past every field. It is the only copy of the two actions;
// the buttons sit outside the form and submit it through the form attribute.
const ACTIONS =
  "provider-form-actions provider-form-wide sticky bottom-0 z-10 -mx-5 flex h-14 shrink-0 items-center justify-end gap-3 border-t border-border-subtle bg-card px-5";
const SECTION = "provider-form-wide col-span-full text-sm font-semibold text-foreground";
const SELECT = "input h-8 w-full rounded-md border border-control-border bg-secondary px-3 text-sm text-foreground";
// Stat values default to the 24px `text-xl`; the queue strip is a readout, not
// the page headline, so each value steps down to the 17px `text-lg` step.
const STAT_VALUE = "text-lg";

export function AnalysisQueuePanel() {
  const { t } = useI18n();
  const confirm = useConfirm();
  const [form, setForm] = useState<QueueForm | null>(null);
  const [view, setView] = useState<QueueView | null>(null);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState("");

  useEffect(() => {
    let cancelled = false;
    requestJSON(apiPaths.settingsAnalysisQueue)
      .then((payload: QueueView) => {
        if (cancelled) return;
        setView(payload);
        setForm(formFromPayload(payload));
        setLoadError("");
      })
      .catch((error: Error) => {
        if (!cancelled) setLoadError(error.message);
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, []);

  const update = <K extends keyof QueueForm>(key: K, value: QueueForm[K]) =>
    setForm((current) => (current ? { ...current, [key]: value } : current));
  const save = useWriteMutation({
    mutationFn: (settings: SettingsWriteInput) => patchJSON(apiPaths.settingsAnalysisQueue, settings),
    inputSchema: settingsWriteInputSchema,
    success: "system.queueSaved",
    error: "system.queueSaveFailed",
    onSuccess: (payload: QueueView | null) => {
      setView(payload);
      setForm(formFromPayload(payload));
    },
  });
  const resetBackfill = useWriteMutation({
    mutationFn: () => postJSON(apiPaths.analysisQueueResetBackfill, {}),
    success: "system.queueResetDone",
    error: "system.queueSaveFailed",
    onSuccess: (payload: QueueView | null) => {
      setView(payload);
      setForm(formFromPayload(payload));
    },
  });
  const confirmResetBackfill = async () => {
    if (!(await confirm({ title: t("system.queueResetConfirm"), tone: "danger" }))) return;
    resetBackfill.mutate();
  };

  if (loadError) {
    return (
      <Card as="section" className="rounded-xl shadow-[var(--shadow-xs)]">
        <EmptyState title={t("system.queueUnavailable")} detail={loadError} tone="danger" compact />
      </Card>
    );
  }
  if (loading || !form || !view) {
    return (
      <Card as="section" className="rounded-xl shadow-[var(--shadow-xs)]">
        <p className="system-note text-xs leading-relaxed text-muted-foreground">{t("system.loading")}</p>
      </Card>
    );
  }

  const depth = view.queue || {};
  const backfill = view.backfill || {};
  const completed = Boolean(backfill.completed_at);
  const cursorAt = backfill.project_through || backfill.completed_at;
  const idle = [depth.fresh_queued, depth.backfill_queued, depth.running, depth.failed, depth.attributed].every(
    (count) => (count || 0) === 0,
  );

  return (
    <SystemPanel
      title={t("system.queueTitle")}
      description={t("system.queueIntro")}
      actions={
        view.runtime_attached || completed ? (
          <div className="trace-tag-group flex flex-wrap items-center gap-2">
            {view.runtime_attached ? <InlineTag tone="green">{t("system.queueAttached")}</InlineTag> : null}
            {completed ? <InlineTag tone="accent">{t("system.queueBackfillComplete")}</InlineTag> : null}
          </div>
        ) : undefined
      }
    >
      <StatStrip columns={5}>
        <Stat
          label={t("system.queueFreshQueued")}
          value={<span className={STAT_VALUE}>{formatRawNumber(depth.fresh_queued || 0)}</span>}
          detail={t("system.queueRunningDetail", { count: formatRawNumber(depth.fresh_running || 0) })}
        />
        <Stat
          label={t("system.queueBackfillQueued")}
          value={<span className={STAT_VALUE}>{formatRawNumber(depth.backfill_queued || 0)}</span>}
          detail={t("system.queueRunningDetail", { count: formatRawNumber(depth.backfill_running || 0) })}
        />
        <Stat
          label={t("system.queueRunning")}
          value={<span className={STAT_VALUE}>{formatRawNumber(depth.running || 0)}</span>}
          detail={t("system.queueLaneSplit", {
            fresh: formatRawNumber(depth.fresh_running || 0),
            backfill: formatRawNumber(depth.backfill_running || 0),
          })}
        />
        <Stat
          label={t("system.queueFailed")}
          value={<span className={STAT_VALUE}>{formatRawNumber(depth.failed || 0)}</span>}
          detail={t("system.queueFailedExhausted")}
          tone={(depth.failed || 0) > 0 ? "danger" : "default"}
        />
        <Stat
          label={<span className="normal-case">{t("system.queueAttributed")}</span>}
          value={<span className={STAT_VALUE}>{formatRawNumber(depth.attributed || 0)}</span>}
          detail={t("system.queueCumulative")}
        />
      </StatStrip>
      {idle ? (
        <p className="system-note text-sm leading-relaxed text-muted-foreground" role="status">
          {t("system.queueIdle")}
        </p>
      ) : null}

      <form
        id="queue-form"
        className={FORM}
        onSubmit={(event) => {
          event.preventDefault();
          save.mutate(payloadFromForm(form as QueueForm));
        }}
      >
        <section className={FRESH_GRID}>
          <h3 className={SECTION}>{t("system.queueFreshSection")}</h3>
          <label className={FIELD} htmlFor="queue-parse-batch">
            {t("system.queueBatchSize")}
            <Input
              id="queue-parse-batch"
              className="border-control-border"
              type="number"
              min="1"
              max="500"
              value={form.parse_batch_size}
              onChange={(event) => update("parse_batch_size", event.target.value)}
              disabled={save.isPending}
            />
            <span className="system-note text-xs leading-relaxed text-muted-foreground">{t("system.queueBatchSizeHint")}</span>
          </label>
          <label className={FIELD} htmlFor="queue-parse-interval">
            {t("system.queueInterval")}
            <Input
              id="queue-parse-interval"
              className="border-control-border"
              type="number"
              min="200"
              step="100"
              value={form.parse_interval_ms}
              onChange={(event) => update("parse_interval_ms", event.target.value)}
              disabled={save.isPending}
            />
            <span className="system-note text-xs leading-relaxed text-muted-foreground">{t("system.queueIntervalHint")}</span>
          </label>
          <label className={FIELD} htmlFor="queue-parse-max-attempts">
            {t("system.queueMaxAttempts")}
            <Input
              id="queue-parse-max-attempts"
              className="border-control-border"
              type="number"
              min="1"
              max="20"
              value={form.parse_max_attempts}
              onChange={(event) => update("parse_max_attempts", event.target.value)}
              disabled={save.isPending}
            />
            <span className="system-note text-xs leading-relaxed text-muted-foreground">{t("system.queueMaxAttemptsHint")}</span>
          </label>
        </section>

        <section className={GRID}>
          <h3 className={SECTION}>{t("system.queueBackfillSection")}</h3>
          <label className={CHECK} htmlFor="queue-backfill-enabled">
            <Switch
              id="queue-backfill-enabled"
              className="border-control-border"
              checked={form.backfill_enabled}
              onCheckedChange={(checked) => update("backfill_enabled", checked)}
              aria-label={t("system.queueBackfillEnabled")}
              disabled={save.isPending}
            />
            <span>{t("system.queueBackfillEnabled")}</span>
          </label>
          <label className={FIELD} htmlFor="queue-backfill-batch">
            {t("system.queueBackfillBatchSize")}
            <Input
              id="queue-backfill-batch"
              className="border-control-border"
              type="number"
              min="1"
              max="200"
              value={form.backfill_batch_size}
              onChange={(event) => update("backfill_batch_size", event.target.value)}
              disabled={save.isPending}
            />
          </label>
          <label className={FIELD} htmlFor="queue-backfill-interval">
            {t("system.queueBackfillInterval")}
            <Input
              id="queue-backfill-interval"
              className="border-control-border"
              type="number"
              min="200"
              step="100"
              value={form.backfill_interval_ms}
              onChange={(event) => update("backfill_interval_ms", event.target.value)}
              disabled={save.isPending}
            />
          </label>
          <label className={FIELD} htmlFor="queue-backfill-chunk">
            {t("system.queueBackfillChunk")}
            <Input
              id="queue-backfill-chunk"
              className="border-control-border"
              type="number"
              min="1"
              max="5000"
              value={form.backfill_chunk_size}
              onChange={(event) => update("backfill_chunk_size", event.target.value)}
              disabled={save.isPending}
            />
            <span className="system-note text-xs leading-relaxed text-muted-foreground">{t("system.queueBackfillChunkHint")}</span>
          </label>
          <label className={FIELD} htmlFor="queue-backfill-watermark">
            {t("system.queueBackfillWatermark")}
            <Input
              id="queue-backfill-watermark"
              className="border-control-border"
              type="number"
              min="1"
              max="10000"
              value={form.backfill_low_watermark}
              onChange={(event) => update("backfill_low_watermark", event.target.value)}
              disabled={save.isPending}
            />
            <span className="system-note text-xs leading-relaxed text-muted-foreground">{t("system.queueBackfillWatermarkHint")}</span>
          </label>
          <label className={FIELD} htmlFor="queue-backfill-scope">
            {t("system.queueBackfillScope")}
            <select
              id="queue-backfill-scope"
              className={SELECT}
              value={form.backfill_scope}
              onChange={(event) => update("backfill_scope", event.target.value as QueueForm["backfill_scope"])}
              disabled={save.isPending}
            >
              <option value="declarers">{t("system.queueScopeDeclarers")}</option>
              <option value="all">{t("system.queueScopeAll")}</option>
            </select>
            <span className="system-note text-xs leading-relaxed text-muted-foreground">{t("system.queueBackfillScopeHint")}</span>
          </label>
        </section>

        <section className={GRID}>
          <h3 className={SECTION}>{t("system.queueAnalysisSection")}</h3>
          <label className={FIELD} htmlFor="queue-analysis-batch">
            {t("system.queueAnalysisBatchSize")}
            <Input
              id="queue-analysis-batch"
              className="border-control-border"
              type="number"
              min="1"
              max="500"
              value={form.analysis_batch_size}
              onChange={(event) => update("analysis_batch_size", event.target.value)}
              disabled={save.isPending}
            />
          </label>
          <label className={FIELD} htmlFor="queue-analysis-interval">
            {t("system.queueAnalysisInterval")}
            <Input
              id="queue-analysis-interval"
              className="border-control-border"
              type="number"
              min="200"
              step="100"
              value={form.analysis_interval_ms}
              onChange={(event) => update("analysis_interval_ms", event.target.value)}
              disabled={save.isPending}
            />
          </label>
        </section>
      </form>

      <p className="system-note text-xs leading-relaxed text-muted-foreground">
        {cursorAt
          ? t(completed ? "system.queueCursorComplete" : "system.queueCursor", { time: formatDateTime(cursorAt) })
          : t("system.queueCursorIdle")}
      </p>
      <p className="system-note text-xs leading-relaxed text-muted-foreground">{t("system.queueScope")}</p>

      <div className={ACTIONS} data-slot="queue-actions">
        {save.isPending || resetBackfill.isPending ? <InlineTag tone="gold">{t("common.saving")}</InlineTag> : null}
        <Button
          variant="ghost"
          type="button"
          disabled={resetBackfill.isPending}
          onClick={() => {
            void confirmResetBackfill();
          }}
        >
          {/* Not "reset": this clears the sweep cursor and queues history again,
              behind a confirmation. A reader who reads it as "discard my
              edits" would confirm a re-run they did not ask for. */}
          {t("system.queueResetBackfill")}
        </Button>
        <Button variant="primary" type="submit" form="queue-form" disabled={save.isPending}>
          {t("system.queueSaveChanges")}
        </Button>
      </div>
    </SystemPanel>
  );
}

function formFromPayload(payload: QueueView | null | undefined): QueueForm {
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

function payloadFromForm(form: QueueForm) {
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
