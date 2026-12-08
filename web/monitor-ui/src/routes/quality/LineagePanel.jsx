import React, { useCallback, useEffect, useState } from "react";
import { Link, useSearchParams } from "react-router-dom";
import { Search } from "lucide-react";
import { Badge } from "../../components/ui/badge";
import { Button } from "../../components/ui/button";
import { Input } from "../../components/ui/input";
import { Panel } from "../../components/ui/surface";
import { ErrorRegion, LoadingRegion } from "../../components/ui/states";
import { EmptyState } from "../../components/common/EmptyState";
import { CodeBlock } from "../../components/common/Display";
import { DetailMetaPill } from "../../components/common/Badges";
import { apiPaths, apiURL, requestJSON } from "../../lib/api";
import { useI18n } from "../../lib/i18n";
import { formatDateTime, setOrDeleteParam } from "../../lib/monitor";

/**
 * 质量 → 请求链路.
 *
 * A Responses request is answered by several internal model exchanges; this tab
 * answers "what happened inside that request" by looking the entry exchange up
 * by its Responses request id (or a request-audit id) and showing the entry, the
 * execution events and every model call. The lookup stays in the URL so a
 * lineage a reader is investigating can be shared with the person who has to
 * read it next.
 */
export function LineagePanel() {
  const { t } = useI18n();
  const [searchParams, setSearchParams] = useSearchParams();
  const responseID = searchParams.get("response_id") || "";
  const requestAuditID = searchParams.get("request_audit_id") || "";
  const [traceForm, setTraceForm] = useState({ responseID, requestAuditID });
  const [traceState, setTraceState] = useState({ loading: false, data: null, error: "" });

  useEffect(() => {
    setTraceForm({ responseID, requestAuditID });
  }, [responseID, requestAuditID]);

  const loadTrace = useCallback(
    (signal) => {
      if (!responseID && !requestAuditID) {
        setTraceState({ loading: false, data: null, error: "" });
        return Promise.resolve();
      }
      const traceParams = new URLSearchParams();
      if (responseID) traceParams.set("response_id", responseID);
      if (requestAuditID) traceParams.set("request_audit_id", requestAuditID);
      setTraceState((current) => ({ ...current, loading: true, error: "" }));
      return requestJSON(apiURL(apiPaths.responsesAuditTrace, traceParams), { signal })
        .then((data) => {
          if (signal?.aborted) return;
          setTraceState({ loading: false, data, error: "" });
        })
        .catch((error) => {
          if (signal?.aborted || error.name === "AbortError") return;
          setTraceState({ loading: false, data: null, error: error.message || t("audit.loadResponsesTraceError") });
        });
    },
    [responseID, requestAuditID, t],
  );

  useEffect(() => {
    const controller = new AbortController();
    loadTrace(controller.signal);
    return () => controller.abort();
  }, [loadTrace]);

  const applyTraceQuery = (event) => {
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
  const retry = () => {
    loadTrace();
  };

  return (
    <Panel
      header={
        <span className="flex min-w-0 flex-col">
          <span>{t("lineage.traceTitle")}</span>
          <span className="text-xs font-normal text-faint">{t("lineage.traceHint")}</span>
        </span>
      }
      actions={
        traceState.data ? (
          <Badge tone={traceState.data.request_audit?.status === "completed" ? "success" : "warning"}>
            {traceState.data.request_audit?.status || t("lineage.loaded")}
          </Badge>
        ) : null
      }
    >
      <form className="flex flex-wrap items-center gap-2" onSubmit={applyTraceQuery}>
        <Input
          className="w-[240px] min-w-[200px]"
          type="search"
          placeholder={t("audit.responseId")}
          aria-label={t("audit.responseId")}
          value={traceForm.responseID}
          onChange={(event) => setTraceForm((current) => ({ ...current, responseID: event.target.value }))}
        />
        <Input
          className="w-[240px] min-w-[200px]"
          type="search"
          placeholder={t("audit.requestAuditId")}
          aria-label={t("audit.requestAuditId")}
          value={traceForm.requestAuditID}
          onChange={(event) => setTraceForm((current) => ({ ...current, requestAuditID: event.target.value }))}
        />
        <Button
          variant="primary"
          type="submit"
          disabled={!traceForm.responseID.trim() && !traceForm.requestAuditID.trim()}
        >
          <Search size={13} aria-hidden="true" />
          {t("audit.loadTrace")}
        </Button>
        <Button variant="subtle" type="button" onClick={resetTraceQuery}>
          {t("lineage.clear")}
        </Button>
      </form>

      <div className="mt-4 flex min-w-0 flex-col gap-4">
        {!responseID && !requestAuditID ? (
          <EmptyState title={t("audit.noResponsesTrace")} detail={t("audit.noResponsesTraceDetail")} compact />
        ) : null}
        {traceState.loading ? <LoadingRegion label={t("audit.loadingResponsesTrace")} rows={5} columns={3} /> : null}
        {traceState.error ? (
          <ErrorRegion
            title={t("audit.loadResponsesTraceError")}
            detail={traceState.error}
            onRetry={retry}
            retryLabel={t("quality.retry")}
          />
        ) : null}
        {traceState.data ? <ResponsesAuditTrace trace={traceState.data} /> : null}
      </div>
    </Panel>
  );
}

function SectionHeading({ title, count }) {
  return (
    <div className="flex items-center justify-between gap-2 border-b border-border-subtle pb-1.5">
      <h3 className="text-label font-semibold tracking-[0.08em] text-faint uppercase">{title}</h3>
      {count === undefined || count === null ? null : <Badge>{count}</Badge>}
    </div>
  );
}

function ResponsesAuditTrace({ trace }) {
  const { t } = useI18n();
  const audit = trace.request_audit || {};
  const events = trace.events || [];
  const entryExchange = trace.entry_exchange || null;
  const exchanges = trace.model_exchanges?.length ? trace.model_exchanges : (trace.upstream_exchanges || []);
  return (
    <div className="flex min-w-0 flex-col gap-4">
      <section className="flex min-w-0 flex-col gap-2">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex min-w-0 items-baseline gap-2">
            <strong className="truncate text-sm font-medium text-foreground">
              {audit.method || t("lineage.requestFallback")} {audit.path || "/v1/responses"}
            </strong>
            <span className="truncate font-mono text-xs text-faint">{audit.id || trace.query?.request_audit_id || "-"}</span>
          </div>
          <div className="flex flex-wrap items-center gap-1.5">
            <Badge tone={audit.status === "completed" ? "success" : audit.error_text ? "danger" : "warning"}>
              {audit.status || t("lineage.unknown")}
            </Badge>
            {audit.response_id ? <Badge tone="accent">{audit.response_id}</Badge> : null}
          </div>
        </div>
        <div className="flex flex-wrap gap-1.5">
          <DetailMetaPill label={t("lineage.created")} value={formatDateTime(audit.created_at)} />
          <DetailMetaPill label={t("lineage.conversation")} value={audit.conversation_id || "-"} mono />
          <DetailMetaPill label={t("lineage.clientRequest")} value={audit.client_request_id || "-"} mono />
          <DetailMetaPill label={t("lineage.bodySha256")} value={audit.body_sha256 || "-"} mono />
        </div>
        {audit.error_text ? (
          <pre className="m-0 overflow-auto rounded-md border border-danger-border bg-danger-soft p-2 font-mono text-xs break-words whitespace-pre-wrap text-danger-strong">
            {audit.error_text}
          </pre>
        ) : null}
        <div className="grid gap-3 lg:grid-cols-2">
          <div className="flex min-w-0 flex-col gap-1">
            <span className="text-label font-semibold tracking-[0.08em] text-faint uppercase">{t("audit.bodyPreview")}</span>
            <CodeBlock value={audit.body_preview || t("lineage.empty")} />
          </div>
          <div className="flex min-w-0 flex-col gap-1">
            <span className="text-label font-semibold tracking-[0.08em] text-faint uppercase">{t("audit.headers")}</span>
            <CodeBlock value={formatJSON(audit.header_json, t)} />
          </div>
        </div>
      </section>

      {entryExchange ? <ResponsesEntryExchangeSummary exchange={entryExchange} /> : null}

      <section className="flex min-w-0 flex-col gap-2">
        <SectionHeading title={t("audit.executionEvents")} count={events.length} />
        {events.length ? (
          <ul className="divide-y divide-border-subtle">
            {events.map((event) => {
              const failed = event.status === "failed" || event.status === "rejected";
              return (
                <li key={event.id} className="flex min-w-0 flex-col gap-1.5 py-2">
                  <div className="flex flex-wrap items-baseline gap-2">
                    <span aria-hidden="true" className={failed ? "size-1.5 rounded-pill bg-danger" : "size-1.5 rounded-pill bg-success"} />
                    <strong className="truncate text-sm font-medium text-foreground">{event.event_type || t("lineage.event")}</strong>
                    <span className="text-xs text-faint tabular-nums">{formatDateTime(event.occurred_at)}</span>
                    <Badge tone={failed ? "danger" : "default"}>{event.status || event.phase || t("lineage.event")}</Badge>
                  </div>
                  <div className="flex flex-wrap gap-1.5">
                    <DetailMetaPill label={t("lineage.phase")} value={event.phase || "-"} />
                    <DetailMetaPill label={t("lineage.eventId")} value={event.id || "-"} mono />
                    <DetailMetaPill label={t("lineage.response")} value={event.response_id || "-"} mono />
                  </div>
                  {event.message ? <p className="text-xs text-muted-foreground">{event.message}</p> : null}
                  {hasObjectFields(event.details_json) ? <CodeBlock value={formatJSON(event.details_json, t)} /> : null}
                </li>
              );
            })}
          </ul>
        ) : (
          <EmptyState title={t("lineage.noExecutionEvents")} detail={t("lineage.noExecutionEventsDetail")} compact />
        )}
      </section>

      <section className="flex min-w-0 flex-col gap-2">
        <SectionHeading title={t("audit.modelExchanges")} count={exchanges.length} />
        {exchanges.length ? (
          <ResponsesExchangeTable exchanges={exchanges} />
        ) : (
          <EmptyState title={t("lineage.noModelExchanges")} detail={t("lineage.noModelExchangesDetail")} compact />
        )}
      </section>
    </div>
  );
}

function ResponsesEntryExchangeSummary({ exchange }) {
  const { t } = useI18n();
  const failed = Boolean(exchange.error_text) || Number(exchange.status_code || 0) >= 400;
  return (
    <section className="flex min-w-0 flex-col gap-2">
      <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border-subtle pb-1.5">
        <h3 className="text-label font-semibold tracking-[0.08em] text-faint uppercase">{t("audit.entryExchange")}</h3>
        <Badge tone={failed ? "danger" : "success"}>
          {exchange.status_code || (exchange.error_text ? t("lineage.error") : t("lineage.entry"))}
        </Badge>
      </div>
      <div className="flex flex-wrap gap-1.5">
        <DetailMetaPill label={t("lineage.kind")} value={exchangeLabel(exchange.exchange_kind || "entry", t)} />
        <DetailMetaPill label={t("lineage.role")} value={exchangeLabel(exchange.exchange_role || "-", t)} />
        <DetailMetaPill label={t("lineage.sequence")} value={formatSequence(exchange.sequence_index)} />
        <DetailMetaPill label={t("common.model")} value={exchange.model || "-"} />
        <DetailMetaPill label={t("lineage.provider")} value={exchange.provider || "-"} />
        <DetailMetaPill label={t("common.endpoint")} value={exchange.endpoint || "-"} mono />
        <DetailMetaPill label={t("lineage.cassette")} value={exchange.cassette_path || "-"} mono />
      </div>
      {exchange.error_text ? (
        <pre className="m-0 overflow-auto rounded-md border border-danger-border bg-danger-soft p-2 font-mono text-xs break-words whitespace-pre-wrap text-danger-strong">
          {exchange.error_text}
        </pre>
      ) : null}
    </section>
  );
}

function ResponsesExchangeTable({ exchanges }) {
  const { t } = useI18n();
  return (
    <div className="min-w-0 overflow-auto rounded-md border border-border-subtle">
      <table className="w-full border-collapse text-sm">
        <thead>
          <tr className="border-b border-border-subtle bg-secondary text-label font-semibold tracking-[0.08em] text-faint uppercase">
            <th scope="col" className="px-3 py-2 text-left">{t("lineage.exchange")}</th>
            <th scope="col" className="px-3 py-2 text-left">{t("lineage.modelProvider")}</th>
            <th scope="col" className="px-3 py-2 text-left">{t("common.endpoint")}</th>
            <th scope="col" className="px-3 py-2 text-left">{t("lineage.status")}</th>
            <th scope="col" className="px-3 py-2 text-left">{t("common.trace")}</th>
            <th scope="col" className="px-3 py-2 text-left">{t("lineage.cassette")}</th>
            <th scope="col" className="px-3 py-2 text-left">{t("lineage.started")}</th>
          </tr>
        </thead>
        <tbody>
          {exchanges.map((exchange) => {
            const failed = Boolean(exchange.error_text) || Number(exchange.status_code || 0) >= 400;
            return (
              <tr
                key={exchange.id || exchange.trace_id || `${exchange.exchange_role || "exchange"}-${exchange.sequence_index || 0}`}
                className="border-b border-border-subtle last:border-b-0"
              >
                <td className="px-3 py-2 align-top">
                  <span className="flex min-w-0 flex-col">
                    <span className="truncate text-foreground">{exchangeLabel(exchange.exchange_role || exchange.exchange_kind || "model", t)}</span>
                    <span className="truncate text-xs text-faint">
                      {exchangeLabel(exchange.exchange_kind || "model", t)} / {t("lineage.seq")} {formatSequence(exchange.sequence_index)}
                    </span>
                  </span>
                </td>
                <td className="px-3 py-2 align-top">
                  <span className="flex min-w-0 flex-col">
                    <span className="truncate text-foreground">{exchange.model || "-"}</span>
                    <span className="truncate text-xs text-faint">{exchange.provider || exchange.upstream_id || exchange.route_target || "-"}</span>
                  </span>
                </td>
                <td className="px-3 py-2 align-top font-mono text-xs text-muted-foreground">{exchange.endpoint || "-"}</td>
                <td className="px-3 py-2 align-top">
                  <Badge tone={failed ? "danger" : "success"}>
                    {exchange.status_code || (exchange.error_text ? t("lineage.error") : "-")}
                  </Badge>
                </td>
                <td className="max-w-[16rem] truncate px-3 py-2 align-top font-mono text-xs text-muted-foreground">
                  {exchange.trace_id ? (
                    <Link className="text-brand hover:underline" to={`/traces/${encodeURIComponent(exchange.trace_id)}`}>
                      {exchange.trace_id}
                    </Link>
                  ) : (
                    exchange.id || "-"
                  )}
                </td>
                <td className="max-w-[16rem] truncate px-3 py-2 align-top font-mono text-xs text-muted-foreground">
                  {exchange.cassette_path || "-"}
                </td>
                <td className="px-3 py-2 align-top text-xs text-muted-foreground tabular-nums">{formatDateTime(exchange.started_at)}</td>
              </tr>
            );
          })}
        </tbody>
      </table>
      {exchanges.some((exchange) => exchange.error_text) ? (
        <ul className="divide-y divide-border-subtle border-t border-border-subtle">
          {exchanges
            .filter((exchange) => exchange.error_text)
            .map((exchange) => (
              <li key={`error-${exchange.id || exchange.trace_id || exchange.sequence_index}`} className="px-3 py-2 text-xs break-words text-danger">
                {exchange.error_text}
              </li>
            ))}
        </ul>
      ) : null}
    </div>
  );
}

function formatSequence(value) {
  return Number.isFinite(Number(value)) && Number(value) !== 0 ? String(value) : "0";
}

function exchangeLabel(value = "", t) {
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

function formatJSON(value, t) {
  if (!hasObjectFields(value)) {
    return t("lineage.noJSON");
  }
  return JSON.stringify(value, null, 2);
}

function hasObjectFields(value) {
  return Boolean(value && typeof value === "object" && Object.keys(value).length);
}
