import { useState } from "react";
import { InlineTag, type InlineTagTone } from "@/components/patterns/badges";
import { useConfirm } from "@/components/patterns/confirm-dialog";
import { EmptyState } from "@/components/patterns/empty-state";
import { Stat, StatStrip } from "@/components/patterns/stat-strip";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Switch } from "@/components/ui/switch";
import { useJSON } from "@/hooks/useJSON";
import { apiPaths, apiURL, patchJSON, postJSON } from "@/lib/api";
import { type SettingsWriteInput, settingsWriteInputSchema } from "@/lib/api/writeSchemas";
import { useI18n } from "@/lib/i18n";
import { formatDateTime, formatDuration, formatRawNumber } from "@/lib/monitor";
import { useWriteMutation } from "@/lib/mutations";
import { formatBytes, SystemFact, SystemFacts, SystemPanel, SystemSubhead } from "./format";

/**
 * The parsing and historical-backfill queue.
 *
 * The page is a status view first: it shows whether the deployment runs the
 * embedded or an external NATS transport, whether the broker and the worker are
 * attached, the parse/backfill ledger counts and the live JetStream state for
 * each work topic. Runtime policy (retry bound and backfill pacing) lives in a
 * configuration dialog so the common case stays a read, not a form. The
 * deployment-level transport (mode, URL, stream prefix, embedded store) is
 * read-only here because changing it is a restart decision owned by
 * config/config.yaml and Docker Compose.
 */

type QueueDepth = {
  fresh_queued?: number;
  fresh_running?: number;
  backfill_queued?: number;
  backfill_running?: number;
  running?: number;
  failed?: number;
  attributed?: number;
  analysis_queued?: number;
  analysis_running?: number;
  oldest_queued_age_seconds?: number;
  oldest_parse_queued_age_seconds?: number;
  oldest_analysis_queued_age_seconds?: number;
  stuck_running_threshold_seconds?: number;
  stuck_running?: number;
  stuck_parse_running?: number;
  stuck_analysis_running?: number;
};

type QueueBackfill = {
  project_through?: string;
  completed_at?: string | null;
};

type QueueTransport = {
  backend?: string;
  mode?: string;
  stream_prefix?: string;
  connected?: boolean;
  embedded_store_dir?: string;
  external_url?: string;
};

type QueueTopic = {
  topic?: string;
  stream?: string;
  subject?: string;
  messages?: number;
  bytes?: number;
  consumers?: number;
  consumer?: string;
  pending?: number;
  ack_pending?: number;
  redelivered?: number;
  error?: string;
};

type QueueStats = {
  transport?: QueueTransport;
  topics?: QueueTopic[];
  error?: string;
};

type QueueView = {
  runtime_attached?: boolean;
  parse_max_attempts?: number;
  backfill_enabled?: boolean;
  backfill_batch_size?: number;
  backfill_interval_ms?: number;
  backfill_chunk_size?: number;
  backfill_low_watermark?: number;
  backfill_scope?: string;
  queue?: QueueDepth;
  backfill?: QueueBackfill;
  stats?: QueueStats;
};

type QueueForm = {
  parse_max_attempts: number | string;
  backfill_enabled: boolean;
  backfill_batch_size: number | string;
  backfill_interval_ms: number | string;
  backfill_chunk_size: number | string;
  backfill_low_watermark: number | string;
  backfill_scope: "all" | "declarers";
};

const FIELD = "grid gap-2 font-sans text-xs leading-[1.4] text-muted-foreground";
const CHECK = "col-span-full flex min-h-[42px] items-center gap-2 text-xs text-muted-foreground";
const SECTION = "col-span-full text-sm font-semibold text-foreground";
const SELECT = "input h-8 w-full rounded-md border border-border bg-secondary px-3 text-sm text-foreground";
const TOPIC_GRID = "grid min-w-[40rem] grid-cols-[minmax(0,2fr)_repeat(5,minmax(0,0.75fr))] items-center gap-3";
const TABLE_SHELL = "trace-table system-table system-table--topics overflow-x-auto rounded-xl border border-border-subtle bg-card";
const TABLE_HEAD =
  "trace-table-head system-table-head border-b border-border-subtle bg-secondary px-4 py-2.5 text-label font-semibold tracking-[0.08em] text-faint uppercase";
const TABLE_ROW =
  "trace-row system-row system-table-row--topic border-t-0 border-b border-border-subtle px-4 py-3 last:border-0 hover:bg-accent/40";

// The Compose-side NATS wiring shown in the configuration dialog. It is a
// literal deployment snippet rather than a translated sentence: the variable
// names and values are the interface.
const COMPOSE_QUEUE_SNIPPET = [
  "# Compose-managed NATS (docker-compose.yml)",
  "COMPOSE_PROFILES=nats",
  "TRAJECTA_QUEUE_BACKEND=nats",
  "TRAJECTA_QUEUE_MODE=external",
  "TRAJECTA_QUEUE_NATS_URL=nats://nats:4222",
  "",
  "# Optional overrides",
  "TRAJECTA_QUEUE_NATS_STREAM_PREFIX=trajecta",
  "TRAJECTA_QUEUE_NATS_CREDS_FILE=/run/secrets/nats.creds",
  "TRAJECTA_QUEUE_NATS_TLS_CA=/run/secrets/nats-ca.pem",
].join("\n");

function displayCount(value: number | undefined) {
  return value === undefined ? "—" : formatRawNumber(value);
}

export function AnalysisQueuePanel() {
  const { t } = useI18n();
  const confirm = useConfirm();
  const [configOpen, setConfigOpen] = useState(false);
  const [form, setForm] = useState<QueueForm | null>(null);
  const statusURL = apiURL(apiPaths.settingsAnalysisQueue, { include_stats: 1 });
  const view = useJSON<QueueView>(statusURL, []);

  const update = <K extends keyof QueueForm>(key: K, value: QueueForm[K]) =>
    setForm((current) => (current ? { ...current, [key]: value } : current));
  const save = useWriteMutation<QueueView, SettingsWriteInput>({
    mutationFn: (settings) => patchJSON(apiPaths.settingsAnalysisQueue, settings),
    inputSchema: settingsWriteInputSchema,
    success: "system.queueSaved",
    error: "system.queueSaveFailed",
    invalidate: [["GET", statusURL]],
    onSuccess: () => setConfigOpen(false),
  });
  const resetBackfill = useWriteMutation<QueueView, void>({
    mutationFn: () => postJSON(apiPaths.analysisQueueResetBackfill, {}),
    success: "system.queueResetDone",
    error: "system.queueSaveFailed",
    invalidate: [["GET", statusURL]],
  });
  const confirmResetBackfill = async () => {
    if (!(await confirm({ title: t("system.queueResetConfirm"), tone: "danger" }))) return;
    resetBackfill.mutate();
  };

  if (view.error && !view.data) {
    return (
      <Card as="section" className="rounded-xl shadow-[var(--shadow-xs)]">
        <EmptyState title={t("system.queueUnavailable")} detail={view.error} tone="danger" compact />
      </Card>
    );
  }
  if (!view.data) {
    return (
      <Card as="section" className="rounded-xl shadow-[var(--shadow-xs)]">
        <p className="system-note text-xs leading-relaxed text-muted-foreground">{t("system.loading")}</p>
      </Card>
    );
  }

  const data = view.data;
  const depth = data.queue || {};
  const backfill = data.backfill || {};
  const stats = data.stats;
  const transport = stats?.transport || {};
  const topics = stats?.topics ?? [];
  const completed = Boolean(backfill.completed_at);
  const cursorAt = backfill.project_through || backfill.completed_at;
  const mode = transport.mode || "";
  const modeLabel =
    mode === "embedded"
      ? t("system.queueModeEmbedded")
      : mode === "external"
        ? t("system.queueModeExternal")
        : mode === "memory"
          ? t("system.queueModeMemory")
          : t("system.stateUnknown");
  const modeTone: InlineTagTone = mode === "external" ? "accent" : mode === "embedded" || mode === "memory" ? "default" : "gold";
  const connected = transport.connected;
  const connectionLabel =
    connected === true ? t("system.queueConnected") : connected === false ? t("system.queueDisconnected") : t("system.stateUnknown");
  const backfillEnabledLabel =
    data.backfill_enabled === true ? t("system.stateEnabled") : data.backfill_enabled === false ? t("system.stateDisabled") : "—";
  const scopeLabel =
    data.backfill_scope === "all" ? t("system.queueScopeAll") : data.backfill_scope === "declarers" ? t("system.queueScopeDeclarers") : "—";
  const secondsDuration = (value: number | undefined) => formatDuration((value || 0) * 1000);
  const queuedTotal = (depth.fresh_queued || 0) + (depth.backfill_queued || 0) + (depth.analysis_queued || 0);
  const oldestQueuedValue = queuedTotal > 0 ? secondsDuration(depth.oldest_queued_age_seconds) : "—";
  const oldestQueuedDetail =
    queuedTotal > 0
      ? t("system.queueOldestQueuedDetail", {
          parse: secondsDuration(depth.oldest_parse_queued_age_seconds),
          analysis: secondsDuration(depth.oldest_analysis_queued_age_seconds),
        })
      : undefined;
  const stuckDetail = t("system.queueStuckRunningDetail", {
    parse: formatRawNumber(depth.stuck_parse_running || 0),
    analysis: formatRawNumber(depth.stuck_analysis_running || 0),
    threshold: secondsDuration(depth.stuck_running_threshold_seconds),
  });
  const topicLabel = (topic: string | undefined) => {
    switch (topic) {
      case "parse.fresh":
        return t("system.queueTopicParseFresh");
      case "parse.backfill":
        return t("system.queueTopicParseBackfill");
      case "analysis":
        return t("system.queueTopicAnalysis");
      case "cassette.recorded.fresh":
        return t("system.queueTopicCassetteFresh");
      case "cassette.recorded.backfill":
        return t("system.queueTopicCassetteBackfill");
      case "mask.audit":
        return t("system.queueTopicMaskAudit");
      default:
        return "";
    }
  };
  const openConfig = () => {
    setForm(formFromPayload(data));
    setConfigOpen(true);
  };

  return (
    <>
      {view.error ? (
        <Card as="section" className="rounded-xl shadow-[var(--shadow-xs)]">
          <EmptyState title={t("system.queueUnavailable")} detail={view.error} tone="danger" compact />
        </Card>
      ) : null}
      <SystemPanel
        title={t("system.queueStatusTitle")}
        description={t("system.queueStatusIntro")}
        actions={
          <>
            <InlineTag tone={modeTone}>{modeLabel}</InlineTag>
            <InlineTag tone={data.runtime_attached ? "green" : "gold"}>
              {data.runtime_attached ? t("system.queueAttached") : t("system.queueDetached")}
            </InlineTag>
            <Button variant="primary" size="sm" className="min-h-9" onClick={openConfig}>
              {t("system.queueEditConfig")}
            </Button>
          </>
        }
      >
        <SystemFacts>
          <SystemFact label={t("system.queueConnection")} value={connectionLabel} />
          <SystemFact label={t("system.queueStreamPrefix")} value={transport.stream_prefix} />
          {mode === "external" ? <SystemFact label={t("system.queueExternalURL")} value={transport.external_url} /> : null}
          {mode === "embedded" ? <SystemFact label={t("system.queueStoreDir")} value={transport.embedded_store_dir} /> : null}
          <SystemFact label={t("system.queueTopicsCount")} value={stats ? displayCount(topics.length) : "—"} />
        </SystemFacts>
      </SystemPanel>

      <SystemPanel title={t("system.queueStatsTitle")} description={t("system.queueStatsIntro")}>
        <StatStrip columns={5}>
          <Stat
            label={t("system.queueFreshQueued")}
            value={formatRawNumber(depth.fresh_queued || 0)}
            detail={t("system.queueRunningDetail", { count: formatRawNumber(depth.fresh_running || 0) })}
          />
          <Stat
            label={t("system.queueBackfillQueued")}
            value={formatRawNumber(depth.backfill_queued || 0)}
            detail={t("system.queueRunningDetail", { count: formatRawNumber(depth.backfill_running || 0) })}
          />
          <Stat label={t("system.queueRunning")} value={formatRawNumber(depth.running || 0)} />
          <Stat
            label={t("system.queueFailed")}
            value={formatRawNumber(depth.failed || 0)}
            tone={(depth.failed || 0) > 0 ? "danger" : "default"}
          />
          <Stat label={t("system.queueAttributed")} value={formatRawNumber(depth.attributed || 0)} />
        </StatStrip>

        <SystemSubhead title={t("system.queueHealthTitle")} />
        <StatStrip columns={4}>
          <Stat
            label={t("system.queueAnalysisQueued")}
            value={formatRawNumber(depth.analysis_queued || 0)}
            detail={t("system.queueRunningDetail", { count: formatRawNumber(depth.analysis_running || 0) })}
          />
          <Stat label={t("system.queueAnalysisRunning")} value={formatRawNumber(depth.analysis_running || 0)} />
          <Stat label={t("system.queueOldestQueued")} value={oldestQueuedValue} detail={oldestQueuedDetail} />
          <Stat
            label={t("system.queueStuckRunning")}
            value={formatRawNumber(depth.stuck_running || 0)}
            detail={stuckDetail}
            tone={(depth.stuck_running || 0) > 0 ? "danger" : "default"}
          />
        </StatStrip>
        <p className="system-note m-0 text-xs leading-relaxed text-muted-foreground">{t("system.queueStuckHint")}</p>

        <SystemSubhead title={t("system.queueTopicsTitle")} note={stats ? formatRawNumber(topics.length) : undefined} />
        <p className="system-note m-0 text-xs leading-relaxed text-muted-foreground">{t("system.queueTopicsHint")}</p>
        {!stats || stats.error ? (
          <EmptyState compact tone={stats ? "danger" : "default"} title={t("system.queueStatsUnavailable")} detail={stats?.error} />
        ) : null}
        {topics.length > 0 ? (
          <div className={TABLE_SHELL}>
            <div className={`${TABLE_HEAD} ${TOPIC_GRID}`}>
              <span>{t("system.queueTopicColumn")}</span>
              <span>{t("system.queueTopicMessages")}</span>
              <span>{t("system.queueTopicBytes")}</span>
              <span>{t("system.queueTopicPending")}</span>
              <span>{t("system.queueTopicAckPending")}</span>
              <span>{t("system.queueTopicRedelivered")}</span>
            </div>
            {topics.map((topic) => {
              const failed = Boolean(topic.error);
              const description = topicLabel(topic.topic);
              const detail = [description, topic.stream, topic.subject].filter(Boolean).join(" · ");
              return (
                <div className={`${TABLE_ROW} ${TOPIC_GRID}`} key={topic.topic}>
                  <span className="min-w-0">
                    <span className="mono block font-mono text-sm">{topic.topic || "—"}</span>
                    {detail ? <span className="system-note block text-xs leading-relaxed text-muted-foreground">{detail}</span> : null}
                    {failed ? <span className="block text-xs leading-relaxed text-danger-strong">{topic.error}</span> : null}
                  </span>
                  <span className="mono font-mono text-sm">{failed ? "—" : displayCount(topic.messages)}</span>
                  <span className="mono font-mono text-sm">{failed ? "—" : formatBytes(topic.bytes)}</span>
                  <span className="mono font-mono text-sm">{failed ? "—" : displayCount(topic.pending)}</span>
                  <span className="mono font-mono text-sm">{failed ? "—" : displayCount(topic.ack_pending)}</span>
                  <span className="mono font-mono text-sm">{failed ? "—" : displayCount(topic.redelivered)}</span>
                </div>
              );
            })}
          </div>
        ) : stats && !stats.error ? (
          <p className="system-note m-0 text-xs leading-relaxed text-muted-foreground">{t("system.queueTopicsEmpty")}</p>
        ) : null}
      </SystemPanel>

      <SystemPanel
        title={t("system.queueBackfillTitle")}
        description={t("system.queueBackfillIntro")}
        actions={
          <>
            {completed ? <InlineTag tone="accent">{t("system.queueBackfillComplete")}</InlineTag> : null}
            {resetBackfill.isPending ? <InlineTag tone="gold">{t("common.saving")}</InlineTag> : null}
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
          </>
        }
      >
        <SystemFacts>
          <SystemFact label={t("system.queueBackfillEnabled")} value={backfillEnabledLabel} />
          <SystemFact label={t("system.queueBackfillScope")} value={scopeLabel} />
          <SystemFact label={t("system.queueBackfillBatchSize")} value={displayCount(data.backfill_batch_size)} />
          <SystemFact label={t("system.queueBackfillInterval")} value={displayCount(data.backfill_interval_ms)} />
          <SystemFact label={t("system.queueBackfillChunk")} value={displayCount(data.backfill_chunk_size)} />
          <SystemFact label={t("system.queueBackfillWatermark")} value={displayCount(data.backfill_low_watermark)} />
        </SystemFacts>
        <p className="system-note m-0 text-xs leading-relaxed text-muted-foreground">
          {cursorAt
            ? t(completed ? "system.queueCursorComplete" : "system.queueCursor", { time: formatDateTime(cursorAt) })
            : t("system.queueCursorIdle")}
        </p>
        <p className="system-note m-0 text-xs leading-relaxed text-muted-foreground">{t("system.queueScope")}</p>
      </SystemPanel>

      <Dialog open={configOpen} onOpenChange={setConfigOpen}>
        <DialogContent size="lg" showClose>
          <DialogHeader className="mb-0 pr-8">
            <DialogTitle>{t("system.queueConfigTitle")}</DialogTitle>
            <DialogDescription>{t("system.queueConfigIntro")}</DialogDescription>
          </DialogHeader>
          {form ? (
            <form
              className="flex flex-col gap-4"
              onSubmit={(event) => {
                event.preventDefault();
                save.mutate(payloadFromForm(form));
              }}
            >
              <div className="grid grid-cols-1 gap-3.5 sm:grid-cols-2">
                <h3 className={SECTION}>{t("system.queueRuntimePolicy")}</h3>
                <label className={`${FIELD} col-span-full`} htmlFor="queue-parse-max-attempts">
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
                  <span className="system-note text-xs leading-relaxed text-muted-foreground">{t("system.queueMaxAttemptsHint")}</span>
                </label>

                <h3 className={SECTION}>{t("system.queueBackfillSection")}</h3>
                <label className={CHECK} htmlFor="queue-backfill-enabled">
                  <Switch
                    id="queue-backfill-enabled"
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
                    type="number"
                    min="1"
                    max="10000"
                    value={form.backfill_low_watermark}
                    onChange={(event) => update("backfill_low_watermark", event.target.value)}
                    disabled={save.isPending}
                  />
                  <span className="system-note text-xs leading-relaxed text-muted-foreground">
                    {t("system.queueBackfillWatermarkHint")}
                  </span>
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

                <h3 className={SECTION}>{t("system.queueDeploymentSection")}</h3>
                <div className="col-span-full flex flex-col gap-3">
                  <SystemFacts>
                    <SystemFact label={t("system.queueModeLabel")} value={modeLabel} />
                    <SystemFact label={t("system.queueConnection")} value={connectionLabel} />
                    <SystemFact label={t("system.queueStreamPrefix")} value={transport.stream_prefix} />
                    {mode === "external" ? <SystemFact label={t("system.queueExternalURL")} value={transport.external_url} /> : null}
                    {mode === "embedded" ? <SystemFact label={t("system.queueStoreDir")} value={transport.embedded_store_dir} /> : null}
                  </SystemFacts>
                  <p className="system-note m-0 text-xs leading-relaxed text-muted-foreground">{t("system.queueDeploymentHint")}</p>
                  <pre className="code-block m-0 overflow-auto rounded-md border border-border-subtle bg-input p-3 font-mono text-xs leading-relaxed text-foreground">
                    {COMPOSE_QUEUE_SNIPPET}
                  </pre>
                </div>
              </div>
              <DialogFooter className="mt-0 flex flex-wrap justify-end gap-2">
                <DialogClose asChild>
                  <Button variant="ghost" type="button">
                    {t("common.cancel")}
                  </Button>
                </DialogClose>
                <Button variant="primary" type="submit" disabled={save.isPending}>
                  {save.isPending ? t("common.saving") : t("common.save")}
                </Button>
              </DialogFooter>
            </form>
          ) : null}
        </DialogContent>
      </Dialog>
    </>
  );
}

function formFromPayload(payload: QueueView | null | undefined): QueueForm {
  return {
    parse_max_attempts: payload?.parse_max_attempts ?? 3,
    backfill_enabled: Boolean(payload?.backfill_enabled),
    backfill_batch_size: payload?.backfill_batch_size ?? 2,
    backfill_interval_ms: payload?.backfill_interval_ms ?? 5000,
    backfill_chunk_size: payload?.backfill_chunk_size ?? 1000,
    backfill_low_watermark: payload?.backfill_low_watermark ?? 200,
    backfill_scope: payload?.backfill_scope === "all" ? "all" : "declarers",
  };
}

function payloadFromForm(form: QueueForm) {
  return {
    parse_max_attempts: Number(form.parse_max_attempts),
    backfill_enabled: form.backfill_enabled,
    backfill_batch_size: Number(form.backfill_batch_size),
    backfill_interval_ms: Number(form.backfill_interval_ms),
    backfill_chunk_size: Number(form.backfill_chunk_size),
    backfill_low_watermark: Number(form.backfill_low_watermark),
    backfill_scope: form.backfill_scope,
  };
}
