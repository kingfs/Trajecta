import { useEffect, useMemo, useState } from "react";
import { InlineTag } from "@/components/patterns/badges";
import { EmptyState } from "@/components/patterns/empty-state";
import { Button } from "@/components/ui/button";
import { Dialog, DialogClose, DialogContent, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { apiPaths, postJSON } from "@/lib/api";
import type { Channel } from "@/lib/api/schemas";
import { useI18n } from "@/lib/i18n";
import { formatCount } from "@/lib/monitor";
import { useWriteMutation } from "@/lib/mutations";
import { cn } from "@/lib/utils";
import { MetaMetric } from "./ChannelMetric";
import type { ProviderProbeReport } from "./ChannelsPage";

/*
 * The channel-list probe dialog: preview the probe report, then apply the
 * detected channel-level fields. The detail page has its own single-channel
 * probe button; this dialog is what the list row's Probe action opens.
 */

const UPPER_LABEL = "m-0 text-label font-semibold uppercase tracking-[0.08em] text-faint";
const MUTED_COPY = "m-0 text-xs leading-relaxed text-muted-foreground";
const TAG_ROW = "flex flex-wrap items-center gap-1.5";
const PROBE_CARD = "flex min-w-0 flex-col gap-3 rounded-lg border border-border-subtle bg-secondary p-4";

type ProviderProbeBatchReport = { reports?: ProviderProbeReport[] };

type ProviderProbeApplyItem = {
  channel_id?: string;
  status?: string;
  applied?: boolean;
  applied_fields?: string[];
  skipped_reason?: string;
};

type ProviderProbeApplyResult = {
  applied?: ProviderProbeApplyItem[];
  status?: string;
};

type ProbeBatchRow = {
  providerID: string;
  providerName: string;
  baseURL: string;
  status: string;
  warnings: string[];
  capabilities: string[];
  fillableCapabilities: string[];
  fillableCount: number;
  currentAPIType: string;
  currentProtocolFamily: string;
  suggestedAPIType: string;
  suggestedProtocolFamily: string;
  apiTypeFillable: boolean;
  protocolFillable: boolean;
};

type ProbeBatchSummary = {
  rows: ProbeBatchRow[];
  detected: number;
  unknown: number;
  errors: number;
  applyable: ProbeBatchRow[];
};

const CAPABILITY_KEYS = ["responses", "chat_completions", "tool_calling", "models", "embeddings", "tokenize"] as const;
type CapabilityKey = (typeof CAPABILITY_KEYS)[number];
type CapabilityFlags = Partial<Record<CapabilityKey, boolean>>;
const BATCH_APPLY_CAPABILITIES = new Set<string>(CAPABILITY_KEYS);

function capabilityUnset(current: CapabilityFlags, capability: string): boolean {
  const known = CAPABILITY_KEYS.find((key) => key === capability);
  return known !== undefined && current[known] === undefined;
}

function normalizeCapabilities(value: Partial<Record<CapabilityKey, boolean>> | undefined): CapabilityFlags {
  const capabilities: CapabilityFlags = {};
  for (const key of CAPABILITY_KEYS) {
    const flag = value?.[key];
    if (typeof flag === "boolean") {
      capabilities[key] = flag;
    }
  }
  return capabilities;
}

function providerProbeBatchApplyPayload(channelID = "") {
  return channelID ? { channel_id: channelID } : {};
}

function buildProbeBatchRow(report: ProviderProbeReport, providerMap: Map<string, Channel>): ProbeBatchRow {
  const providerID = report.provider_id || "";
  const provider: Partial<Channel> = providerMap.get(providerID) || {};
  const capabilities = Array.isArray(report.capabilities) ? report.capabilities : [];
  const currentCapabilities = normalizeCapabilities(provider.capabilities);
  const fillableCapabilities = capabilities.filter(
    (capability) => BATCH_APPLY_CAPABILITIES.has(capability) && capabilityUnset(currentCapabilities, capability),
  );
  const currentAPIType = provider.api_type || report.specified_api_type || "";
  const currentProtocolFamily = provider.protocol_family || report.specified_protocol_family || "";
  const suggestedAPIType = report.suggested_api_type || "";
  const suggestedProtocolFamily = report.suggested_protocol_family || "";
  const apiTypeFillable = Boolean(suggestedAPIType && !currentAPIType);
  const protocolFillable = Boolean(suggestedProtocolFamily && !currentProtocolFamily);
  const fillableCount = Number(apiTypeFillable) + Number(protocolFillable) + fillableCapabilities.length;
  return {
    providerID,
    providerName: provider.name || "",
    baseURL: report.base_url || provider.base_url || "",
    status: report.status || "unknown",
    warnings: Array.isArray(report.warnings) ? report.warnings : [],
    capabilities,
    fillableCapabilities,
    fillableCount,
    currentAPIType,
    currentProtocolFamily,
    suggestedAPIType,
    suggestedProtocolFamily,
    apiTypeFillable,
    protocolFillable,
  };
}

function summarizeProbeBatchReport(report: ProviderProbeBatchReport | null, providerMap: Map<string, Channel>): ProbeBatchSummary {
  const rows = (Array.isArray(report?.reports) ? (report?.reports ?? []) : []).map((item) => buildProbeBatchRow(item, providerMap));
  return rows.reduce<ProbeBatchSummary>(
    (state, row) => {
      if (row.status === "detected") {
        state.detected += 1;
      } else if (row.status === "error") {
        state.errors += 1;
      } else {
        state.unknown += 1;
      }
      if (row.status === "detected" && row.fillableCount > 0) {
        state.applyable.push(row);
      }
      state.rows.push(row);
      return state;
    },
    { rows: [], detected: 0, unknown: 0, errors: 0, applyable: [] },
  );
}

function formatProviderProbeApplyResult(
  result: ProviderProbeApplyResult = {},
  t: (key: string, values?: Record<string, unknown>) => string = (key) => key,
): string {
  const applied = Array.isArray(result.applied) ? result.applied : [];
  if (applied.length) {
    const updated = applied.filter((item) => item.applied).length;
    return t("providers.appliedSkipped", { applied: formatCount(updated), skipped: formatCount(applied.length - updated) });
  }
  if (result.status) {
    return result.status;
  }
  return t("providers.backendReceived");
}

function ProviderProbeBatchRow({ row }: { row: ProbeBatchRow }) {
  const { t } = useI18n();
  return (
    <div
      className={cn(
        PROBE_CARD,
        row.status === "error" && "border-danger-border bg-danger-soft",
        "provider-probe-card",
        row.status === "error" && "provider-probe-card-failed",
      )}
    >
      <div className="flex min-w-0 flex-wrap items-start justify-between gap-3 provider-probe-card-head">
        <div>
          <p className={cn(UPPER_LABEL, "eyebrow")}>{row.providerID || t("providers.providerFallback")}</p>
          <h3 className="m-0 text-sm font-semibold break-words text-foreground">
            {row.providerName || row.providerID || row.baseURL || t("providers.unnamed")}
          </h3>
        </div>
        <div className={cn(TAG_ROW, "trace-tag-group")}>
          <InlineTag tone={row.status === "detected" ? "green" : row.status === "error" ? "danger" : "gold"}>
            {row.status || "unknown"}
          </InlineTag>
          {row.fillableCount ? <InlineTag tone="accent">{t("providers.fillable", { count: row.fillableCount })}</InlineTag> : null}
        </div>
      </div>
      <div className="grid grid-cols-1 gap-2 sm:grid-cols-3 detail-meta-strip">
        <MetaMetric
          label={t("providers.apiType")}
          value={row.suggestedAPIType || "-"}
          detail={row.apiTypeFillable ? t("providers.missing") : row.currentAPIType ? t("providers.set") : ""}
        />
        <MetaMetric
          label={t("providers.protocol")}
          value={row.suggestedProtocolFamily || "-"}
          detail={row.protocolFillable ? t("providers.missing") : row.currentProtocolFamily ? t("providers.set") : ""}
        />
        <MetaMetric
          label={t("providers.capabilities")}
          value={row.capabilities.length ? row.capabilities.join(", ") : "-"}
          detail={row.fillableCapabilities.length ? t("providers.unset", { count: row.fillableCapabilities.length }) : ""}
        />
      </div>
      {row.warnings.length ? <p className={cn(MUTED_COPY, "trace-subline")}>{row.warnings.join(" · ")}</p> : null}
      {!row.fillableCount && row.status === "detected" ? (
        <p className={cn(MUTED_COPY, "trace-subline")}>{t("providers.suggestionsExplicit")}</p>
      ) : null}
    </div>
  );
}

export function ChannelProbeDialog({ provider, onClose, onApplied }: { provider: Channel; onClose: () => void; onApplied?: () => void }) {
  const { t } = useI18n();
  const [report, setReport] = useState<ProviderProbeBatchReport | null>(null);
  const [applyResult, setApplyResult] = useState<ProviderProbeApplyResult | null>(null);
  const providerMap = useMemo(() => new Map<string, Channel>([[provider.id, provider]]), [provider]);
  const summary = useMemo(() => summarizeProbeBatchReport(report, providerMap), [report, providerMap]);
  const row = summary.rows[0] || null;

  const previewReport = useWriteMutation<ProviderProbeBatchReport, void>({
    mutationFn: () => postJSON(apiPaths.providerProbeReport, providerProbeBatchApplyPayload(provider.id)),
    error: "providers.probeFailed",
    onSuccess: (nextReport) => {
      setApplyResult(null);
      setReport(nextReport);
    },
  });

  const applyDetected = useWriteMutation<ProviderProbeApplyResult, void>({
    mutationFn: () => postJSON(apiPaths.providerProbeApply, providerProbeBatchApplyPayload(provider.id)),
    error: "providers.probeFailed",
    onSuccess: (result) => {
      setApplyResult(result);
      onApplied?.();
    },
  });

  const busy = previewReport.isPending ? "preview" : applyDetected.isPending ? "apply" : "";

  // biome-ignore lint/correctness/useExhaustiveDependencies: the preview probe is fired once when the dialog opens; `previewReport` is a fresh mutate function on every render, so depending on it would re-probe forever
  useEffect(() => {
    previewReport.mutate();
  }, []);

  return (
    <Dialog open onOpenChange={(next) => (next ? undefined : onClose())}>
      <DialogContent
        className={cn(
          "flex max-h-[86vh] w-[720px] max-w-[92vw] flex-col gap-4 overflow-y-auto rounded-xl border border-border-subtle bg-card p-5 text-foreground shadow-lg",
          "provider-probe-modal",
        )}
        aria-labelledby="provider-probe-title"
      >
        <DialogHeader className="mb-0">
          <div>
            <p className={cn(UPPER_LABEL, "eyebrow")}>{provider.provider_preset || "channel"}</p>
            <DialogTitle id="provider-probe-title">{t("providers.probeTitle")}</DialogTitle>
          </div>
          <DialogClose asChild>
            <Button variant="default" size="icon" type="button" aria-label={t("common.close")}>
              x
            </Button>
          </DialogClose>
        </DialogHeader>
        <div className="grid grid-cols-1 gap-2 sm:grid-cols-3 provider-probe-dialog-summary">
          <MetaMetric label={t("providers.providerFallback")} value={provider.name || provider.id} />
          <MetaMetric label={t("providers.detected")} value={formatCount(summary.detected)} />
          <MetaMetric label={t("providers.applyable")} value={formatCount(summary.applyable.length)} />
        </div>
        {busy === "preview" && !report ? (
          <EmptyState title={t("providers.runningProbe")} detail={t("providers.runningProbeDetail")} compact />
        ) : null}
        {row ? <ProviderProbeBatchRow row={row} /> : null}
        {report && !row ? <EmptyState title={t("providers.noProbe")} detail={t("providers.noProbeDetail")} compact /> : null}
        {applyResult ? (
          <p className={cn(MUTED_COPY, "trace-subline")}>
            {t("providers.applyAccepted", { result: formatProviderProbeApplyResult(applyResult, t) })}
          </p>
        ) : null}
        <DialogFooter className="mt-0 flex flex-wrap justify-end gap-2">
          <Button variant="ghost" type="button" onClick={() => previewReport.mutate()} disabled={busy === "preview"}>
            {busy === "preview" ? t("providers.probing") : t("providers.runAgain")}
          </Button>
          <Button
            variant="primary"
            type="button"
            onClick={() => applyDetected.mutate()}
            disabled={busy === "apply" || !summary.applyable.length}
          >
            {busy === "apply" ? t("providers.applying") : t("providers.applySuggestions")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
