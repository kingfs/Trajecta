import React, { useEffect, useRef, useState } from "react";
import { Badge } from "../../components/ui/badge";
import { Button } from "../../components/ui/button";
import { Surface } from "../../components/ui/surface";
import { CollapsibleCard, CodeBlock } from "../../components/common/Display";
import { EmptyState } from "../../components/common/EmptyState";
import { ProtocolTree } from "../../components/monitor/ProtocolTree";
import { TraceTransformDiff } from "../../components/monitor/TraceTransformDiff";
import { useI18n } from "../../lib/i18n";
import {
  formatMillis as formatStepMillis,
  formatRatioPercent,
  formatThroughput,
  formatTokens,
  isAnthropicExchange,
  observedUsage,
  throughput as stepThroughput,
} from "../../lib/sessionSteps";

/*
 * The 原始数据 tab: the bytes on both sides of the exchange, and what the
 * parser made of them.
 *
 * It absorbed the retired 协议 tab because the parsed trees are a reading of the
 * same payload - a reader who opens 原始数据 is asking "what was actually sent",
 * and the parsed nodes are the answer in a shape a human can scan. The
 * transform diff sits at the top because it is the one fact the raw pair
 * cannot show on its own: what the proxy rewrote between the two.
 */

function ProtocolColumn({ title, value, wrap, focused = false, innerRef }) {
  return (
    <div
      ref={innerRef}
      className={[
        "flex min-w-0 flex-col rounded-md border bg-[var(--surface-inset)]",
        focused ? "border-brand-border ring-2 ring-ring ring-inset" : "border-border-subtle",
      ].join(" ")}
    >
      <div className="border-b border-border-subtle px-3 py-1.5 text-label font-semibold tracking-[0.08em] text-faint uppercase">{title}</div>
      <pre className={`m-0 overflow-auto p-3 font-mono text-xs leading-relaxed ${wrap ? "whitespace-pre-wrap" : "whitespace-pre"}`}>{value}</pre>
    </div>
  );
}

function RawProtocolPanel({ raw, focusTarget = "" }) {
  const { t } = useI18n();
  const [wrap, setWrap] = useState(false);
  const requestRef = useRef(null);
  const responseRef = useRef(null);

  useEffect(() => {
    if (focusTarget === "request" && requestRef.current) {
      requestRef.current.scrollIntoView({ block: "start", behavior: "smooth" });
      return;
    }
    if (focusTarget === "response" && responseRef.current) {
      responseRef.current.scrollIntoView({ block: "start", behavior: "smooth" });
    }
  }, [focusTarget]);

  if (raw.error) {
    return <EmptyState title={t("traceDetail.loadRawError")} detail={raw.error} tone="danger" />;
  }
  if (raw.loading && !raw.data) {
    return <EmptyState title={t("traceDetail.loadingRaw")} detail={t("traceDetail.loadingRawDetail")} />;
  }

  return (
    <Surface as="section" className="flex min-w-0 flex-col">
      <header className="flex shrink-0 flex-wrap items-center justify-between gap-3 border-b border-border-subtle px-4 py-2.5">
        <h2 className="text-sm font-semibold text-foreground">{t("traceDetail.requestResponse")}</h2>
        <label className="flex cursor-pointer items-center gap-2 text-xs text-muted-foreground">
          <input
            type="checkbox"
            className="accent-[var(--accent-solid)]"
            checked={wrap}
            onChange={(event) => setWrap(event.target.checked)}
          />
          {t("traceDetail.wrapLines")}
        </label>
      </header>
      <div className="grid min-w-0 gap-3 p-4 lg:grid-cols-2">
        <ProtocolColumn
          innerRef={requestRef}
          title={t("traceDetail.request")}
          value={raw.data?.request_protocol || ""}
          wrap={wrap}
          focused={focusTarget === "request"}
        />
        <ProtocolColumn
          innerRef={responseRef}
          title={t("traceDetail.response")}
          value={raw.data?.response_protocol || ""}
          wrap={wrap}
          focused={focusTarget === "response"}
        />
      </div>
    </Surface>
  );
}

function countSemanticNodes(nodes = []) {
  let total = 0;
  for (const node of nodes) {
    total += 1 + countSemanticNodes(node.children || []);
  }
  return total;
}

function ProtocolSection({ title, hint, nodes = [] }) {
  const { t } = useI18n();
  return (
    <section className="flex min-w-0 flex-col gap-2">
      <div className="flex min-w-0 flex-wrap items-start justify-between gap-2">
        <div className="flex min-w-0 flex-col gap-0.5">
          <h3 className="text-xs font-semibold text-foreground">{title}</h3>
          {hint ? <p className="text-label leading-relaxed text-faint">{hint}</p> : null}
        </div>
        <Badge>{t("traceDetail.nodeCount", { count: countSemanticNodes(nodes) })}</Badge>
      </div>
      {nodes.length ? (
        <ProtocolTree nodes={nodes} t={t} />
      ) : (
        <EmptyState title={t("traceDetail.emptyProtocolSection")} detail={t("traceDetail.emptyProtocolSectionDetail")} compact />
      )}
    </section>
  );
}

function ProtocolPanel({ observation, isStream = false, busy = false, focusTarget = "", onRefresh }) {
  const { t } = useI18n();
  const panelRef = useRef(null);

  // A notification about a parse failure links here with `focus=observation`:
  // the tab is already the answer, and scrolling the panel up is what puts the
  // summary - status, parser, warnings - in front of the reader who followed it.
  //
  // The panel mounts while the parse is still loading, so a one-shot effect on
  // `focusTarget` runs against a short page and the reader is left at the top
  // once the trees arrive. Re-running when the observation lands, after a frame
  // so the layout is settled, is what makes the deep link actually arrive.
  useEffect(() => {
    if (focusTarget !== "observation") {
      return undefined;
    }
    const frame = requestAnimationFrame(() => {
      panelRef.current?.scrollIntoView({ block: "start", behavior: "smooth" });
    });
    return () => cancelAnimationFrame(frame);
  }, [focusTarget, observation, busy]);

  const refresh = (
    <Button variant="primary" size="sm" type="button" disabled={busy} onClick={onRefresh}>
      {busy ? t("traceDetail.refreshing") : t("traceDetail.refreshAnalysis")}
    </Button>
  );

  if (observation.error) {
    return (
      <Surface as="section" className="flex min-w-0 flex-col">
        <header className="flex shrink-0 items-center justify-between gap-3 border-b border-border-subtle px-4 py-2.5">
          <h2 className="text-sm font-semibold text-foreground">{t("audit.protocol")}</h2>
          {refresh}
        </header>
        <EmptyState title={t("traceDetail.protocolUnavailable")} detail={observation.error} tone="danger" compact />
      </Surface>
    );
  }
  if (observation.loading && !observation.data) {
    return <EmptyState title={t("traceDetail.loadingProtocol")} detail={t("traceDetail.loadingProtocolDetail")} />;
  }
  const summary = observation.data?.summary;
  const requestTree = observation.data?.request_tree || [];
  const responseTree = observation.data?.response_tree || [];
  if (!observation.data) {
    return (
      <Surface as="section" className="flex min-w-0 flex-col">
        <header className="flex shrink-0 items-center justify-between gap-3 border-b border-border-subtle px-4 py-2.5">
          <h2 className="text-sm font-semibold text-foreground">{t("audit.protocol")}</h2>
          {refresh}
        </header>
        <EmptyState title={t("traceDetail.noProtocolObservation")} detail={t("traceDetail.noProtocolObservationDetail")} compact />
      </Surface>
    );
  }
  // The exchange's own cost, in the same vocabulary as the 统计 tab: the parsed
  // body carries the provider's counters (including cache creation and
  // reasoning tokens, which the index row does not), and the index row fills in
  // the timing a minimal cassette dropped.
  const usage = observation.data?.usage;
  const timings = observation.data?.timings;
  const normalized = usage
    ? observedUsage(usage, {
        anthropic: isAnthropicExchange({ provider: summary?.provider, operation: summary?.operation }),
      })
    : null;
  const ttft = timings?.ttft_ms > 0 && isStream ? timings.ttft_ms : null;
  const decodeMs = ttft !== null && timings?.duration_ms > 0 ? Math.max(0, timings.duration_ms - ttft) : null;
  const tps = normalized ? stepThroughput(normalized.output, decodeMs, timings?.duration_ms) : null;
  const hasExchangeFacts = Boolean(normalized || timings);

  return (
    <Surface
      as="section"
      ref={panelRef}
      className={`flex min-w-0 flex-col ${focusTarget === "observation" ? "ring-2 ring-ring ring-inset" : ""}`}
    >
      <header className="flex shrink-0 flex-wrap items-center justify-between gap-3 border-b border-border-subtle px-4 py-2.5">
        <h2 className="text-sm font-semibold text-foreground">{t("audit.protocol")}</h2>
        <div className="flex flex-wrap items-center gap-1.5">
          <Badge tone={summary?.status === "parsed" ? "success" : "warning"}>{summary?.status || t("traceDetail.unknownStatus")}</Badge>
          <Badge>{summary?.parser || t("traceDetail.parser")}</Badge>
          <Badge>{summary?.provider || t("providers.providerFallback")}</Badge>
          {refresh}
        </div>
      </header>
      <div className="flex min-w-0 flex-col gap-3 p-4">
        <dl className="flex min-w-0 flex-wrap gap-x-4 gap-y-1 text-label">
          {[
            [t("traceDetail.metaModel"), summary?.model || "-"],
            [t("traceDetail.metaOperation"), summary?.operation || "-"],
            [t("traceDetail.parser"), `${summary?.parser || "-"} ${summary?.parser_version || ""}`.trim()],
          ].map(([label, value]) => (
            <div key={label} className="flex items-baseline gap-1.5">
              <dt className="text-faint">{label}</dt>
              <dd className="truncate font-mono text-foreground">{value}</dd>
            </div>
          ))}
        </dl>
        {hasExchangeFacts ? (
          <dl className="flex min-w-0 flex-wrap gap-x-4 gap-y-1 text-label" data-exchange-facts="">
            {normalized ? (
              <>
                <div className="flex items-baseline gap-1.5">
                  <dt className="text-faint">{t("steps.columnContext")}</dt>
                  <dd className="font-mono text-foreground tabular-nums">{formatTokens(normalized.context)}</dd>
                </div>
                <div className="flex items-baseline gap-1.5">
                  <dt className="text-faint">{t("steps.columnOutput")}</dt>
                  <dd className="font-mono text-foreground tabular-nums">{formatTokens(normalized.output)}</dd>
                </div>
                <div className="flex items-baseline gap-1.5">
                  <dt className="text-faint">{t("steps.columnCache")}</dt>
                  <dd className="font-mono text-foreground tabular-nums">{formatRatioPercent(normalized.cacheHit)}</dd>
                </div>
                {normalized.reasoning > 0 ? (
                  <div className="flex items-baseline gap-1.5">
                    <dt className="text-faint">{t("steps.reasoningTokens")}</dt>
                    <dd className="font-mono text-foreground tabular-nums">{formatTokens(normalized.reasoning)}</dd>
                  </div>
                ) : null}
              </>
            ) : null}
            {timings ? (
              <>
                <div className="flex items-baseline gap-1.5">
                  <dt className="text-faint">{t("steps.columnTTFT")}</dt>
                  <dd className="font-mono text-foreground tabular-nums">{formatStepMillis(ttft)}</dd>
                </div>
                <div className="flex items-baseline gap-1.5">
                  <dt className="text-faint">{t("steps.columnModel")}</dt>
                  <dd className="font-mono text-foreground tabular-nums">{formatStepMillis(timings.duration_ms)}</dd>
                </div>
                <div className="flex items-baseline gap-1.5">
                  <dt className="text-faint">{t("steps.columnTPS")}</dt>
                  <dd className="font-mono text-foreground tabular-nums">{formatThroughput(tps)}</dd>
                </div>
              </>
            ) : null}
          </dl>
        ) : null}
        {summary?.warnings ? (
          <CollapsibleCard title={t("traceDetail.parserWarnings")} subtitle={t("traceDetail.tolerantParseNotes")} defaultOpen={false}>
            <CodeBlock value={JSON.stringify(summary.warnings, null, 2)} />
          </CollapsibleCard>
        ) : null}
        {/* Both halves of the parsed exchange, each one a tree that stays
            collapsed until a node is opened. */}
        {requestTree.length || responseTree.length ? (
          <div className="flex min-w-0 flex-col gap-4">
            <ProtocolSection title={t("traceDetail.parsedRequest")} hint={t("traceDetail.parsedRequestHint")} nodes={requestTree} />
            <ProtocolSection title={t("traceDetail.parsedResponse")} hint={t("traceDetail.parsedResponseHint")} nodes={responseTree} />
          </div>
        ) : (
          <EmptyState title={t("traceDetail.noSemanticNodes")} detail={t("traceDetail.noSemanticNodesDetail")} compact />
        )}
      </div>
    </Surface>
  );
}

export function TraceRawPane({
  header,
  raw,
  maskPairs,
  observation,
  isStream,
  busy,
  focusTarget,
  onRefresh,
}) {
  return (
    <div className="flex min-w-0 flex-col gap-4">
      {/* The 转换 diff compares what the client sent with what reached the
          upstream. It reads the same raw payload as the two columns below and
          falls back to the client body when no separate wire body was recorded,
          which is exactly the "nothing was rewritten" case. */}
      <TraceTransformDiff header={header} raw={raw.data} maskPairs={maskPairs} className="" />
      <RawProtocolPanel raw={raw} focusTarget={focusTarget} />
      <ProtocolPanel
        observation={observation}
        isStream={isStream}
        busy={busy}
        focusTarget={focusTarget}
        onRefresh={onRefresh}
      />
    </div>
  );
}
