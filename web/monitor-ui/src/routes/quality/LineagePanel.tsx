import { type FormEvent, useEffect, useState } from "react";
import { Link, useSearchParams } from "react-router-dom";
import { DetailMetaPill, InlineTag } from "@/components/patterns/badges";
import { CodeBlock } from "@/components/patterns/display";
import { EmptyState } from "@/components/patterns/empty-state";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { apiPaths, apiURL, requestJSON } from "@/lib/api";
import { useI18n } from "@/lib/i18n";
import { formatDateTime, setOrDeleteParam } from "@/lib/monitor";

type Translate = (key: string, values?: Record<string, unknown>) => string;

type AuditRecord = {
  id?: string;
  method?: string;
  path?: string;
  status?: string;
  response_id?: string;
  error_text?: string;
  created_at?: string;
  conversation_id?: string;
  client_request_id?: string;
  body_sha256?: string;
  body_preview?: string;
  header_json?: unknown;
};

type ExecutionEvent = {
  id?: string;
  event_type?: string;
  occurred_at?: string;
  status?: string;
  phase?: string;
  response_id?: string;
  message?: string;
  details_json?: unknown;
};

type Exchange = {
  id?: string;
  exchange_kind?: string;
  exchange_role?: string;
  sequence_index?: number;
  model?: string;
  provider?: string;
  upstream_id?: string;
  route_target?: string;
  endpoint?: string;
  cassette_path?: string;
  error_text?: string;
  status_code?: number;
  trace_id?: string;
  started_at?: string;
};

type ResponsesTrace = {
  query?: { request_audit_id?: string };
  request_audit?: AuditRecord;
  events?: ExecutionEvent[];
  entry_exchange?: Exchange | null;
  model_exchanges?: Exchange[];
  upstream_exchanges?: Exchange[];
};

type TraceState = {
  loading: boolean;
  data: ResponsesTrace | null;
  error: string;
};

const PANEL = "rounded-xl border border-border-subtle bg-card p-0 shadow-[0_1px_2px_rgba(0,0,0,0.04)]";
const PANEL_HEAD = "mb-0 flex flex-wrap items-start justify-between gap-3 border-b border-border-subtle px-5 py-4";
const PANEL_BODY = "flex flex-col gap-4 p-5";
const SECTION_TITLE = "text-base font-semibold text-foreground";
const SUBHEAD = "text-sm font-semibold text-foreground";
const TAG_ROW = "flex flex-wrap items-center gap-1.5";
const MUTED = "text-xs leading-relaxed text-muted-foreground";
const LABEL = "text-[11px] font-semibold uppercase tracking-[0.08em] text-faint";
const FILTER_BAR = "filter-bar responses-audit-query mb-0 flex flex-wrap items-end gap-3";
const INNER_HEAD = "flex flex-wrap items-center justify-between gap-3";
const RECORD = "finding-card responses-audit-record grid gap-3 rounded-xl border border-border-subtle bg-secondary p-4";
const FINDING_HEAD = "flex flex-wrap items-start justify-between gap-3";
const EXCHANGE_GRID =
  "grid grid-cols-[0.9fr_1fr_0.9fr_0.42fr_0.9fr_1.2fr_0.85fr] items-center gap-3 max-[1100px]:grid-cols-1 max-[1100px]:gap-2";
const ERROR_PRE =
  "timeline-message responses-audit-error m-0 block whitespace-pre-wrap break-words font-mono text-xs leading-relaxed text-danger";
const TIMELINE_DOT = "timeline-dot size-[11px] rounded-full";
const TIMELINE_CARD = "timeline-card rounded-xl border border-border-subtle bg-secondary p-4 shadow-sm";

export function LineagePanel() {
  const { t } = useI18n();
  const [searchParams, setSearchParams] = useSearchParams();
  const responseID = searchParams.get("response_id") || "";
  const requestAuditID = searchParams.get("request_audit_id") || "";
  const [traceForm, setTraceForm] = useState({ responseID, requestAuditID });
  const [traceState, setTraceState] = useState<TraceState>({ loading: false, data: null, error: "" });

  useEffect(() => {
    setTraceForm({ responseID, requestAuditID });
  }, [responseID, requestAuditID]);

  useEffect(() => {
    if (!responseID && !requestAuditID) {
      setTraceState({ loading: false, data: null, error: "" });
      return undefined;
    }
    let cancelled = false;
    const controller = new AbortController();
    const traceParams = new URLSearchParams();
    if (responseID) {
      traceParams.set("response_id", responseID);
    }
    if (requestAuditID) {
      traceParams.set("request_audit_id", requestAuditID);
    }
    setTraceState((current) => ({ ...current, loading: true, error: "" }));
    requestJSON(apiURL(apiPaths.responsesAuditTrace, traceParams), { signal: controller.signal })
      .then((data: ResponsesTrace) => {
        if (!cancelled) {
          setTraceState({ loading: false, data, error: "" });
        }
      })
      .catch((error: unknown) => {
        const err = error as Error;
        if (cancelled || err.name === "AbortError") {
          return;
        }
        setTraceState({ loading: false, data: null, error: err.message || t("audit.loadResponsesTraceError") });
      });
    return () => {
      cancelled = true;
      controller.abort();
    };
  }, [responseID, requestAuditID, t]);

  const applyTraceQuery = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    const next = new URLSearchParams(searchParams);
    setOrDeleteParam(next, "response_id", traceForm.responseID.trim());
    setOrDeleteParam(next, "request_audit_id", traceForm.requestAuditID.trim());
    setSearchParams(next);
  };
  const resetTraceQuery = () => {
    const next = new URLSearchParams(searchParams);
    next.delete("response_id");
    next.delete("request_audit_id");
    setSearchParams(next);
    setTraceForm({ responseID: "", requestAuditID: "" });
  };

  return (
    <Card as="section" className={`${PANEL} responses-audit-panel block`}>
      <div className={`${PANEL_HEAD} panel-head`}>
        <div className="min-w-0">
          <h2 className={SECTION_TITLE}>{t("audit.responsesTraceTitle")}</h2>
        </div>
        {traceState.data ? (
          <InlineTag tone={traceState.data.request_audit?.status === "completed" ? "green" : "gold"}>
            {traceState.data.request_audit?.status || t("lineage.loaded")}
          </InlineTag>
        ) : null}
      </div>
      <div className={PANEL_BODY}>
        <form className={FILTER_BAR} onSubmit={applyTraceQuery}>
          <Input
            className="min-w-[180px]"
            type="search"
            placeholder={t("audit.responseId")}
            value={traceForm.responseID}
            onChange={(event) => setTraceForm((current) => ({ ...current, responseID: event.target.value }))}
          />
          <Input
            className="min-w-[180px]"
            type="search"
            placeholder={t("audit.requestAuditId")}
            value={traceForm.requestAuditID}
            onChange={(event) => setTraceForm((current) => ({ ...current, requestAuditID: event.target.value }))}
          />
          <Button variant="primary" type="submit" disabled={!traceForm.responseID.trim() && !traceForm.requestAuditID.trim()}>
            {t("audit.loadTrace")}
          </Button>
          <Button variant="ghost" type="button" onClick={resetTraceQuery}>
            {t("audit.clear")}
          </Button>
        </form>
        {!responseID && !requestAuditID ? (
          <EmptyState title={t("audit.noResponsesTrace")} detail={t("audit.noResponsesTraceDetail")} compact />
        ) : null}
        {traceState.loading ? (
          <EmptyState title={t("audit.loadingResponsesTrace")} detail={t("audit.loadingResponsesTraceDetail")} compact />
        ) : null}
        {traceState.error ? (
          <EmptyState title={t("audit.loadResponsesTraceError")} detail={traceState.error} tone="danger" compact />
        ) : null}
        {traceState.data ? <ResponsesAuditTrace trace={traceState.data} /> : null}
      </div>
    </Card>
  );
}

function ResponsesAuditTrace({ trace }: { trace: ResponsesTrace }) {
  const { t } = useI18n();
  const audit = trace.request_audit || {};
  const events = trace.events || [];
  const entryExchange = trace.entry_exchange || null;
  const exchanges = trace.model_exchanges?.length ? trace.model_exchanges : trace.upstream_exchanges || [];
  return (
    <div className="responses-audit-trace flex flex-col gap-4">
      <div className={RECORD}>
        <div className={`${FINDING_HEAD} finding-card-head`}>
          <div className="min-w-0">
            <strong className="block text-sm font-semibold text-foreground">
              {audit.method || t("lineage.requestFallback")} {audit.path || "/v1/responses"}
            </strong>
            <span className={`block ${MUTED}`}>{audit.id || trace.query?.request_audit_id || "-"}</span>
          </div>
          <div className={`${TAG_ROW} trace-tag-group`}>
            <InlineTag tone={audit.status === "completed" ? "green" : audit.error_text ? "danger" : "gold"}>
              {audit.status || t("lineage.unknown")}
            </InlineTag>
            {audit.response_id ? <InlineTag tone="accent">{audit.response_id}</InlineTag> : null}
          </div>
        </div>
        <div className={`${TAG_ROW} detail-meta-strip`}>
          <DetailMetaPill label={t("lineage.created")} value={formatDateTime(audit.created_at)} />
          <DetailMetaPill label={t("lineage.conversation")} value={audit.conversation_id || "-"} mono />
          <DetailMetaPill label={t("lineage.clientRequest")} value={audit.client_request_id || "-"} mono />
          <DetailMetaPill label={t("lineage.bodySha256")} value={audit.body_sha256 || "-"} mono />
        </div>
        {audit.error_text ? <pre className={ERROR_PRE}>{audit.error_text}</pre> : null}
        <div className="responses-audit-json-grid grid grid-cols-1 items-start gap-3 min-[900px]:grid-cols-[minmax(0,1.15fr)_minmax(0,0.85fr)]">
          <div className="min-w-0">
            <div className={`${LABEL} breakdown-title mb-3`}>{t("audit.bodyPreview")}</div>
            <CodeBlock value={audit.body_preview || t("lineage.empty")} />
          </div>
          <div className="min-w-0">
            <div className={`${LABEL} breakdown-title mb-3`}>{t("audit.headers")}</div>
            <CodeBlock value={formatJSON(audit.header_json, t)} />
          </div>
        </div>
      </div>

      {entryExchange ? <ResponsesEntryExchangeSummary exchange={entryExchange} /> : null}

      <section className="responses-audit-section grid gap-3">
        <div className={`${INNER_HEAD} panel-head panel-head-compact`}>
          <div className="min-w-0">
            <h2 className={SUBHEAD}>{t("audit.executionEvents")}</h2>
          </div>
          <InlineTag>{events.length}</InlineTag>
        </div>
        {events.length ? (
          <div className="timeline-list responses-audit-events grid gap-3.5">
            {events.map((event) => (
              <article key={event.id} className="timeline-item grid grid-cols-[26px_minmax(0,1fr)] items-start gap-3.5">
                <div className="timeline-rail flex justify-center pt-2.5">
                  <span
                    className={
                      event.status === "failed" || event.status === "rejected"
                        ? `${TIMELINE_DOT} timeline-dot-danger bg-danger-solid shadow-[0_0_0_6px_var(--danger-soft)]`
                        : `${TIMELINE_DOT} timeline-dot-live bg-brand-solid shadow-[0_0_0_6px_var(--accent-soft)]`
                    }
                  />
                </div>
                <div className={TIMELINE_CARD}>
                  <div className="timeline-head mb-2.5 flex flex-wrap items-center justify-between gap-3.5">
                    <strong className="block text-sm font-semibold text-foreground">{event.event_type || t("lineage.event")}</strong>
                    <span className="font-sans text-xs text-muted-foreground">{formatDateTime(event.occurred_at)}</span>
                    <span className="timeline-badge font-sans text-[11px] uppercase tracking-[0.14em] text-muted-foreground">
                      {event.status || event.phase || t("lineage.event")}
                    </span>
                  </div>
                  <div className={`${TAG_ROW} detail-meta-strip`}>
                    <DetailMetaPill label={t("lineage.phase")} value={event.phase || "-"} />
                    <DetailMetaPill label={t("lineage.eventId")} value={event.id || "-"} mono />
                    <DetailMetaPill label={t("lineage.response")} value={event.response_id || "-"} mono />
                  </div>
                  {event.message ? (
                    <div className="timeline-message mb-3 block whitespace-pre-wrap break-words font-mono text-xs leading-relaxed text-muted-foreground">
                      {event.message}
                    </div>
                  ) : null}
                  {hasObjectFields(event.details_json) ? <CodeBlock value={formatJSON(event.details_json, t)} /> : null}
                </div>
              </article>
            ))}
          </div>
        ) : (
          <EmptyState title={t("lineage.noExecutionEvents")} detail={t("lineage.noExecutionEventsDetail")} compact />
        )}
      </section>

      <section className="responses-audit-section grid gap-3">
        <div className={`${INNER_HEAD} panel-head panel-head-compact`}>
          <div className="min-w-0">
            <h2 className={SUBHEAD}>{t("audit.modelExchanges")}</h2>
          </div>
          <InlineTag>{exchanges.length}</InlineTag>
        </div>
        {exchanges.length ? (
          <ResponsesExchangeTable exchanges={exchanges} />
        ) : (
          <EmptyState title={t("lineage.noModelExchanges")} detail={t("lineage.noModelExchangesDetail")} compact />
        )}
      </section>
    </div>
  );
}

function ResponsesEntryExchangeSummary({ exchange }: { exchange: Exchange }) {
  const { t } = useI18n();
  return (
    <section className="responses-audit-section grid gap-3">
      <div className={`${INNER_HEAD} panel-head panel-head-compact`}>
        <div className="min-w-0">
          <h2 className={SUBHEAD}>{t("audit.entryExchange")}</h2>
        </div>
        <InlineTag tone={exchange.error_text || Number(exchange.status_code || 0) >= 400 ? "danger" : "green"}>
          {exchange.status_code || (exchange.error_text ? t("lineage.error") : t("lineage.entry"))}
        </InlineTag>
      </div>
      <div className={`${TAG_ROW} detail-meta-strip responses-entry-exchange-summary items-start`}>
        <DetailMetaPill label={t("lineage.kind")} value={exchangeLabel(exchange.exchange_kind || "entry", t)} />
        <DetailMetaPill label={t("lineage.role")} value={exchangeLabel(exchange.exchange_role || "-", t)} />
        <DetailMetaPill label={t("lineage.sequence")} value={formatSequence(exchange.sequence_index)} />
        <DetailMetaPill label={t("common.model")} value={exchange.model || "-"} />
        <DetailMetaPill label={t("lineage.provider")} value={exchange.provider || "-"} />
        <DetailMetaPill label={t("common.endpoint")} value={exchange.endpoint || "-"} mono />
        <DetailMetaPill label={t("lineage.cassette")} value={exchange.cassette_path || "-"} mono />
      </div>
      {exchange.error_text ? <pre className={ERROR_PRE}>{exchange.error_text}</pre> : null}
    </section>
  );
}

function ResponsesExchangeTable({ exchanges }: { exchanges: Exchange[] }) {
  const { t } = useI18n();
  return (
    <div className="responses-exchange-table grid overflow-hidden rounded-xl border border-border-subtle bg-card max-[1100px]:rounded-none max-[1100px]:border-0 max-[1100px]:bg-transparent">
      <div
        className={`responses-exchange-head ${EXCHANGE_GRID} bg-secondary px-3 py-2.5 font-sans text-[11px] font-semibold uppercase tracking-[0.08em] text-faint max-[1100px]:hidden`}
      >
        <span>{t("lineage.exchange")}</span>
        <span>{t("lineage.modelProvider")}</span>
        <span>{t("common.endpoint")}</span>
        <span>{t("lineage.status")}</span>
        <span>{t("common.trace")}</span>
        <span>{t("lineage.cassette")}</span>
        <span>{t("lineage.started")}</span>
      </div>
      {exchanges.map((exchange) => (
        <div
          className={`responses-exchange-row ${EXCHANGE_GRID} border-t border-border-subtle px-3 py-3 text-xs max-[1100px]:mb-2.5 max-[1100px]:rounded-xl max-[1100px]:border max-[1100px]:border-border-subtle`}
          key={exchange.id || exchange.trace_id || `${exchange.exchange_role || "exchange"}-${exchange.sequence_index || 0}`}
        >
          <span className="min-w-0 break-words">
            <span className="responses-exchange-primary block text-sm font-medium text-foreground">
              {exchangeLabel(exchange.exchange_role || exchange.exchange_kind || "model", t)}
            </span>
            <span className="responses-exchange-subline mt-0.5 block text-xs text-muted-foreground">
              {exchangeLabel(exchange.exchange_kind || "model", t)} / {t("lineage.seq")} {formatSequence(exchange.sequence_index)}
            </span>
          </span>
          <span className="min-w-0 break-words">
            <span className="responses-exchange-primary block text-sm font-medium text-foreground">{exchange.model || "-"}</span>
            <span className="responses-exchange-subline mt-0.5 block text-xs text-muted-foreground">
              {exchange.provider || exchange.upstream_id || exchange.route_target || "-"}
            </span>
          </span>
          <span className="mono min-w-0 break-words font-mono">{exchange.endpoint || "-"}</span>
          <span className="min-w-0 break-words">
            <InlineTag tone={exchange.error_text || Number(exchange.status_code || 0) >= 400 ? "danger" : "green"}>
              {exchange.status_code || (exchange.error_text ? t("lineage.error") : "-")}
            </InlineTag>
          </span>
          <span className="mono min-w-0 break-words font-mono">
            {exchange.trace_id ? (
              <Link className="text-brand hover:underline" to={`/traces/${encodeURIComponent(exchange.trace_id)}`}>
                {exchange.trace_id}
              </Link>
            ) : (
              exchange.id || "-"
            )}
          </span>
          <span className="mono min-w-0 break-words font-mono">{exchange.cassette_path || "-"}</span>
          <span className="min-w-0 break-words">{formatDateTime(exchange.started_at)}</span>
          {exchange.error_text ? (
            <span className="responses-exchange-error col-span-full font-mono text-xs text-danger">{exchange.error_text}</span>
          ) : null}
        </div>
      ))}
    </div>
  );
}

function formatSequence(value: unknown) {
  return Number.isFinite(Number(value)) && Number(value) !== 0 ? String(value) : "0";
}

function exchangeLabel(value = "", t: Translate) {
  switch (String(value || "").trim()) {
    case "primary_model_call":
      return t("lineage.model");
    case "client_request":
      return t("lineage.request");
    case "upstream_model_call":
    case "model_call":
      return t("lineage.model");
    case "model":
      return t("lineage.model");
    case "entry":
      return t("lineage.request");
    case "-":
      return "-";
    default:
      return value || "-";
  }
}

function formatJSON(value: unknown, t: Translate) {
  if (!hasObjectFields(value)) {
    return t("lineage.noJSON");
  }
  return JSON.stringify(value, null, 2);
}

function hasObjectFields(value: unknown) {
  return Boolean(value && typeof value === "object" && Object.keys(value).length);
}
