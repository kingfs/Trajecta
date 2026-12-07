import { useEffect, useState } from "react";
import { InlineTag } from "@/components/patterns/badges";
import { useConfirm } from "@/components/patterns/confirm-dialog";
import { StatCard } from "@/components/patterns/display";
import { EmptyState } from "@/components/patterns/empty-state";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Switch } from "@/components/ui/switch";
import { apiPaths, patchJSON, postJSON, requestJSON } from "@/lib/api";
import { useI18n } from "@/lib/i18n";
import { formatDateTime, formatRawNumber } from "@/lib/monitor";
import { useWriteMutation } from "@/lib/mutations";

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
    mutationFn: () => patchJSON(apiPaths.settingsAnalysisQueue, payloadFromForm(form as QueueForm)),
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
      <Card as="section">
        <EmptyState title={t("system.queueUnavailable")} detail={loadError} tone="danger" compact />
      </Card>
    );
  }
  if (loading || !form || !view) {
    return (
      <Card as="section">
        <p className="system-note">{t("system.loading")}</p>
      </Card>
    );
  }

  const depth = view.queue || {};
  const backfill = view.backfill || {};
  const completed = Boolean(backfill.completed_at);
  const cursorAt = backfill.project_through || backfill.completed_at;

  return (
    <Card as="section">
      <div className="panel-head">
        <div>
          <h2>{t("system.queueTitle")}</h2>
          <p className="system-note">{t("system.queueIntro")}</p>
        </div>
        <div className="trace-tag-group">
          {view.runtime_attached ? (
            <InlineTag tone="green">{t("system.queueAttached")}</InlineTag>
          ) : (
            <InlineTag tone="gold">{t("system.queueDetached")}</InlineTag>
          )}
          {completed ? <InlineTag tone="accent">{t("system.queueBackfillComplete")}</InlineTag> : null}
        </div>
      </div>

      <div className="hero-grid hero-grid-compact">
        <StatCard
          label={t("system.queueFreshQueued")}
          value={formatRawNumber(depth.fresh_queued || 0)}
          detail={t("system.queueRunningDetail", { count: formatRawNumber(depth.fresh_running || 0) })}
        />
        <StatCard
          label={t("system.queueBackfillQueued")}
          value={formatRawNumber(depth.backfill_queued || 0)}
          detail={t("system.queueRunningDetail", { count: formatRawNumber(depth.backfill_running || 0) })}
        />
        <StatCard label={t("system.queueRunning")} value={formatRawNumber(depth.running || 0)} />
        <StatCard
          label={t("system.queueFailed")}
          value={formatRawNumber(depth.failed || 0)}
          accent={(depth.failed || 0) > 0 ? "accent-red" : ""}
        />
        <StatCard label={t("system.queueAttributed")} value={formatRawNumber(depth.attributed || 0)} />
      </div>

      <form
        className="provider-form provider-form-modal"
        onSubmit={(event) => {
          event.preventDefault();
          save.mutate();
        }}
      >
        <h3 className="provider-form-wide">{t("system.queueFreshSection")}</h3>
        <label htmlFor="queue-parse-batch">
          {t("system.queueBatchSize")}
          <Input
            id="queue-parse-batch"
            type="number"
            min="1"
            max="500"
            value={form.parse_batch_size}
            onChange={(event) => update("parse_batch_size", event.target.value)}
            disabled={save.isPending}
          />
          <span className="system-note">{t("system.queueBatchSizeHint")}</span>
        </label>
        <label htmlFor="queue-parse-interval">
          {t("system.queueInterval")}
          <Input
            id="queue-parse-interval"
            type="number"
            min="200"
            step="100"
            value={form.parse_interval_ms}
            onChange={(event) => update("parse_interval_ms", event.target.value)}
            disabled={save.isPending}
          />
          <span className="system-note">{t("system.queueIntervalHint")}</span>
        </label>
        <label htmlFor="queue-parse-max-attempts">
          {t("system.queueMaxAttempts")}
          <Input
            id="queue-parse-max-attempts"
            type="number"
            min="1"
            max="20"
            value={form.parse_max_attempts}
            onChange={(event) => update("parse_max_attempts", event.target.value)}
            disabled={save.isPending}
          />
          <span className="system-note">{t("system.queueMaxAttemptsHint")}</span>
        </label>

        <h3 className="provider-form-wide">{t("system.queueBackfillSection")}</h3>
        <label className="provider-form-check provider-form-wide" htmlFor="queue-backfill-enabled">
          <Switch
            id="queue-backfill-enabled"
            checked={form.backfill_enabled}
            onCheckedChange={(checked) => update("backfill_enabled", checked)}
            aria-label={t("system.queueBackfillEnabled")}
            disabled={save.isPending}
          />
          <span>{t("system.queueBackfillEnabled")}</span>
        </label>
        <label htmlFor="queue-backfill-batch">
          {t("system.queueBackfillBatchSize")}
          <Input
            id="queue-backfill-batch"
            type="number"
            min="1"
            max="200"
            value={form.backfill_batch_size}
            onChange={(event) => update("backfill_batch_size", event.target.value)}
            disabled={save.isPending}
          />
        </label>
        <label htmlFor="queue-backfill-interval">
          {t("system.queueBackfillInterval")}
          <Input
            id="queue-backfill-interval"
            type="number"
            min="200"
            step="100"
            value={form.backfill_interval_ms}
            onChange={(event) => update("backfill_interval_ms", event.target.value)}
            disabled={save.isPending}
          />
        </label>
        <label htmlFor="queue-backfill-chunk">
          {t("system.queueBackfillChunk")}
          <Input
            id="queue-backfill-chunk"
            type="number"
            min="1"
            max="5000"
            value={form.backfill_chunk_size}
            onChange={(event) => update("backfill_chunk_size", event.target.value)}
            disabled={save.isPending}
          />
          <span className="system-note">{t("system.queueBackfillChunkHint")}</span>
        </label>
        <label htmlFor="queue-backfill-watermark">
          {t("system.queueBackfillWatermark")}
          <Input
            id="queue-backfill-watermark"
            type="number"
            min="1"
            max="10000"
            value={form.backfill_low_watermark}
            onChange={(event) => update("backfill_low_watermark", event.target.value)}
            disabled={save.isPending}
          />
          <span className="system-note">{t("system.queueBackfillWatermarkHint")}</span>
        </label>

        <label htmlFor="queue-backfill-scope">
          {t("system.queueBackfillScope")}
          <select
            id="queue-backfill-scope"
            className="input"
            value={form.backfill_scope}
            onChange={(event) => update("backfill_scope", event.target.value as QueueForm["backfill_scope"])}
            disabled={save.isPending}
          >
            <option value="declarers">{t("system.queueScopeDeclarers")}</option>
            <option value="all">{t("system.queueScopeAll")}</option>
          </select>
          <span className="system-note">{t("system.queueBackfillScopeHint")}</span>
        </label>

        <h3 className="provider-form-wide">{t("system.queueAnalysisSection")}</h3>
        <label htmlFor="queue-analysis-batch">
          {t("system.queueAnalysisBatchSize")}
          <Input
            id="queue-analysis-batch"
            type="number"
            min="1"
            max="500"
            value={form.analysis_batch_size}
            onChange={(event) => update("analysis_batch_size", event.target.value)}
            disabled={save.isPending}
          />
        </label>
        <label htmlFor="queue-analysis-interval">
          {t("system.queueAnalysisInterval")}
          <Input
            id="queue-analysis-interval"
            type="number"
            min="200"
            step="100"
            value={form.analysis_interval_ms}
            onChange={(event) => update("analysis_interval_ms", event.target.value)}
            disabled={save.isPending}
          />
        </label>

        <div className="provider-form-actions provider-form-wide">
          <Button variant="primary" type="submit" disabled={save.isPending}>
            {t("common.save")}
          </Button>
          <Button
            variant="ghost"
            type="button"
            disabled={resetBackfill.isPending}
            onClick={() => {
              void confirmResetBackfill();
            }}
          >
            {t("system.queueResetBackfill")}
          </Button>
          {save.isPending || resetBackfill.isPending ? <InlineTag tone="gold">{t("common.saving")}</InlineTag> : null}
        </div>
      </form>

      <p className="system-note">
        {cursorAt
          ? t(completed ? "system.queueCursorComplete" : "system.queueCursor", { time: formatDateTime(cursorAt) })
          : t("system.queueCursorIdle")}
      </p>
      <p className="system-note">{t("system.queueScope")}</p>
    </Card>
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
