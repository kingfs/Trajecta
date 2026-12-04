import React, { useEffect, useMemo, useState } from "react";
import { useNavigate, useSearchParams } from "react-router-dom";
import { toast } from "sonner";
import { Columns3, Filter, Search } from "lucide-react";
 import { Button } from "../../components/ui/button";
 import { Input } from "../../components/ui/input";
 import { Badge } from "../../components/ui/badge";
 import { DataTable } from "../../components/ui/data-table";
 import { Popover, PopoverContent, PopoverTrigger } from "../../components/ui/popover";
 import { Sheet, SheetContent, SheetSection, SheetSectionTitle } from "../../components/ui/sheet";
 import { Panel } from "../../components/ui/surface";
import { EmptyState } from "../../components/common/EmptyState";
import { Pager } from "../../components/common/Pager";
import { StatCard } from "../../components/common/Display";
import { useJSON } from "../../hooks/useJSON";
import { useI18n } from "../../lib/i18n";
 import { apiPaths, apiURL } from "../../lib/api";
 import { copyText } from "../../lib/clipboard";
 import { buildTraceLink, formatDuration, formatTokenCount, formatDateTime, formatEndpointTag, formatFailureReason, formatProviderTag, normalizeListWindow, setOrDeleteParam } from "../../lib/monitor";
 import { KNOWN_HARNESS_IDS } from "../../lib/harness";
 import { cn } from "../../lib/utils";

/*
 * 流量 → 请求.
 *
 * The old panel was a form with five text inputs and a 50-row pager. Three
 * things were missing and all three are what a reader does with a trace list:
 * keep the list while reading one row (the inspector sheet), narrow by the
 * facets that are already on screen (the chip row), and move without the mouse
 * (j/k/Enter/Esc).
 *
 * The URL remains the state: every filter and the page live in the query
 * string, so a view can be bookmarked and shared.
 */
const PAGE_SIZE = 50;
const OBSERVATION_OPTIONS = ["", "unparsed", "parsed", "failed", "queued", "running"];
const OBSERVATION_LABEL = {
  unparsed: "requests.unparsed",
  parsed: "requests.parsed",
  failed: "requests.parseFailed",
  queued: "requests.parseQueued",
  running: "requests.parseRunning",
};
const COLUMNS = [
  { id: "time", label: "live.time", width: "128px" },
  { id: "endpoint", label: "live.endpoint", width: "140px" },
  { id: "model", label: "requests.model", width: "minmax(0,1.5fr)" },
  { id: "status", label: "common.status", width: "88px" },
  { id: "duration", label: "live.duration", width: "104px" },
  { id: "tokens", label: "common.tokens", width: "104px" },
  { id: "session", label: "traffic.tabSessions", width: "minmax(0,1fr)" },
];

export function RequestsPanel() {
  const { t } = useI18n();
  const navigate = useNavigate();
  const [searchParams, setSearchParams] = useSearchParams();
  const page = Math.max(1, Number.parseInt(searchParams.get("page") || "1", 10) || 1);
  const query = searchParams.get("q") || "";
  const provider = searchParams.get("provider") || "";
  const model = searchParams.get("model") || "";
  const harness = searchParams.get("harness") || "";
  const observation = searchParams.get("observation") || "";
  const windowValue = normalizeListWindow(searchParams.get("window"));

  const [filters, setFilters] = useState({ query, provider, model, harness, observation });
  const [selected, setSelected] = useState(null);
  const [activeId, setActiveId] = useState("");
  const [failOnly, setFailOnly] = useState(false);
  const [hidden, setHidden] = useState(() => new Set());

  const requestParams = new URLSearchParams({ page: String(page), page_size: String(PAGE_SIZE), window: windowValue });
  if (query) requestParams.set("q", query);
  if (provider) requestParams.set("provider", provider);
  if (model) requestParams.set("model", model);
  if (harness) requestParams.set("harness", harness);
  if (observation) requestParams.set("observation", observation);

  const { loading, data, error } = useJSON(apiURL(apiPaths.traces, requestParams), [page, query, provider, model, harness, observation, windowValue]);

  useEffect(() => {
    setFilters({ query, provider, model, harness, observation });
  }, [query, provider, model, harness, observation]);

  const items = data?.items ?? [];
  const stats = data?.stats ?? {};
  const rows = useMemo(() => (failOnly ? items.filter((item) => item.status_code < 200 || item.status_code >= 300) : items), [items, failOnly]);

  const goToPage = (nextPage) => {
    const next = new URLSearchParams(searchParams);
    next.set("page", String(nextPage));
    setSearchParams(next);
  };

  const applyFilters = (event) => {
    event.preventDefault();
    const next = new URLSearchParams(searchParams);
    next.set("page", "1");
    setOrDeleteParam(next, "q", filters.query);
    setOrDeleteParam(next, "provider", filters.provider);
    setOrDeleteParam(next, "model", filters.model);
    setOrDeleteParam(next, "harness", filters.harness);
    setOrDeleteParam(next, "observation", filters.observation);
    setSearchParams(next);
  };

  const resetFilters = () => {
    setFilters({ query: "", provider: "", model: "", harness: "", observation: "" });
    setFailOnly(false);
    const next = new URLSearchParams(searchParams);
    next.set("page", "1");
    for (const key of ["q", "provider", "model", "harness", "observation"]) next.delete(key);
    setSearchParams(next);
  };

  const setObservation = (value) => {
    const next = new URLSearchParams(searchParams);
    next.set("page", "1");
    setOrDeleteParam(next, "observation", value);
    setSearchParams(next);
    setFilters((current) => ({ ...current, observation: value }));
  };

  const columns = useMemo(() => {
    const all = [
      {
        id: "time",
        width: "128px",
        header: t("live.time"),
        cell: (item) => <span className="text-xs text-muted-foreground tabular-nums">{formatDateTime(item.recorded_at)}</span>,
      },
      {
        id: "endpoint",
        width: "140px",
        header: t("live.endpoint"),
        cell: (item) => <Badge>{formatEndpointTag(item.endpoint)}</Badge>,
      },
      {
        id: "model",
        width: "minmax(0,1.5fr)",
        header: t("requests.model"),
        cell: (item) => (
          <span className="flex min-w-0 items-center gap-2">
            <strong className="truncate font-medium text-foreground">{item.model || "unknown-model"}</strong>
            <span className="truncate text-xs text-faint">{formatProviderTag(item.provider)}</span>
          </span>
        ),
      },
      {
        id: "status",
        width: "88px",
        header: t("common.status"),
        cell: (item) => {
          const failed = item.status_code < 200 || item.status_code >= 300;
          return <Badge tone={failed ? "danger" : "success"}>{item.status_code ?? "—"}</Badge>;
        },
      },
      {
        id: "duration",
        width: "104px",
        align: "right",
        header: t("live.duration"),
        cell: (item) => (
          <span className={cn("tabular-nums", item.duration_ms > 5000 && "text-warning")}>{formatDuration(item.duration_ms ?? 0)}</span>
        ),
      },
      {
        id: "tokens",
        width: "104px",
        align: "right",
        header: t("common.tokens"),
        cell: (item) => <span className="tabular-nums">{formatTokenCount(item.total_tokens ?? 0)}</span>,
      },
      {
        id: "session",
        width: "minmax(0,1fr)",
        header: t("traffic.tabSessions"),
        cell: (item) => <span className="truncate text-xs text-muted-foreground">{item.session_id || "—"}</span>,
      },
    ];
    return all.filter((column) => !hidden.has(column.id));
  }, [hidden, t]);

  const activeIndex = rows.findIndex((item) => String(item.id || item.trace_id) === activeId);

  const onKeyDown = (event) => {
    if (rows.length === 0) return;
    if (event.key === "j" || event.key === "ArrowDown") {
      event.preventDefault();
      const next = rows[Math.min(activeIndex + 1, rows.length - 1)];
      if (next) setActiveId(String(next.id || next.trace_id));
      return;
    }
    if (event.key === "k" || event.key === "ArrowUp") {
      event.preventDefault();
      const next = rows[Math.max(activeIndex - 1, 0)];
      if (next) setActiveId(String(next.id || next.trace_id));
      return;
    }
    if (event.key === "Enter" && activeIndex >= 0) {
      event.preventDefault();
      setSelected(rows[activeIndex]);
    }
  };

  const toggleColumn = (id) => {
    setHidden((current) => {
      const next = new Set(current);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  };

  return (
    <>
      <section className="hero-grid">
        <StatCard label={t("common.total")} value={stats.total_request ?? 0} />
        <StatCard label={t("common.avgTtft")} value={formatDuration(stats.avg_ttft ?? 0)} title={`${stats.avg_ttft ?? 0} ms`} />
        <StatCard label={t("common.tokens")} value={formatTokenCount(stats.total_tokens ?? 0)} accent="accent-gold" title={String(stats.total_tokens ?? 0)} />
        <StatCard label={t("common.success")} value={`${Number(stats.success_rate ?? 0).toFixed(1)}%`} accent="accent-green" />
      </section>

      <Panel
        flush
        header={
          <span className="flex items-center gap-2">
            <h2 className="text-sm font-semibold text-foreground">{t("requests.recentTitle")}</h2>
            <Badge tone={failOnly ? "warning" : "default"}>{failOnly ? t("requests.failOnly") : t("common.total")}</Badge>
          </span>
        }
        actions={
          <>
            <Popover>
              <PopoverTrigger asChild>
                <Button variant="ghost" size="sm">
                  <Columns3 size={13} aria-hidden="true" />
                  {t("requests.columns")}
                </Button>
              </PopoverTrigger>
              <PopoverContent align="end" className="w-56 p-2">
                <p className="px-2 py-1 text-label font-semibold tracking-[0.08em] text-faint uppercase">{t("requests.columns")}</p>
                <ul className="space-y-0.5">
                  {COLUMNS.map((column) => (
                    <li key={column.id}>
                      <label className="flex cursor-pointer items-center gap-2 rounded-md px-2 py-1 text-sm hover:bg-accent">
                        <input
                          type="checkbox"
                          className="size-3.5 accent-[var(--accent-solid)]"
                          checked={!hidden.has(column.id)}
                          onChange={() => toggleColumn(column.id)}
                        />
                        <span className="truncate">{t(column.label)}</span>
                      </label>
                    </li>
                  ))}
                </ul>
              </PopoverContent>
            </Popover>
            <Pager page={data?.page ?? page} totalPages={Math.max(data?.total_pages ?? 1, 1)} onChange={goToPage} />
          </>
        }
      >
        <form className="flex flex-wrap items-center gap-2 border-b border-border-subtle p-3" onSubmit={applyFilters}>
          <div className="relative w-[260px]">
            <Search size={13} aria-hidden="true" className="pointer-events-none absolute top-1/2 left-2.5 -translate-y-1/2 text-faint" />
            <Input
              className="w-[260px] min-w-[260px] pl-7"
              type="search"
              placeholder={t("requests.search")}
              value={filters.query}
              onChange={(event) => setFilters((current) => ({ ...current, query: event.target.value }))}
            />
          </div>
          <Input
            className="w-[180px] min-w-[180px]"
            type="text"
            placeholder={t("sessions.provider")}
            value={filters.provider}
            onChange={(event) => setFilters((current) => ({ ...current, provider: event.target.value }))}
          />
          <Input
            className="w-[180px] min-w-[180px]"
            type="text"
            placeholder={t("sessions.model")}
            value={filters.model}
            onChange={(event) => setFilters((current) => ({ ...current, model: event.target.value }))}
          />
          <Input
            className="w-[180px] min-w-[180px]"
            type="text"
            placeholder={t("requests.harnessPlaceholder")}
            aria-label={t("requests.harness")}
            value={filters.harness}
            list="harness-suggestions"
            onChange={(event) => setFilters((current) => ({ ...current, harness: event.target.value }))}
          />
          <datalist id="harness-suggestions">
            {KNOWN_HARNESS_IDS.map((id) => (
              <option key={id} value={id} />
            ))}
          </datalist>
          <select
            className="h-8 rounded-md border border-border bg-input px-2 text-sm text-foreground"
            value={filters.observation}
            onChange={(event) => setFilters((current) => ({ ...current, observation: event.target.value }))}
            aria-label={t("requests.observationStatus")}
          >
            {OBSERVATION_OPTIONS.map((value) => (
              <option key={value || "all"} value={value}>
                {value ? t(OBSERVATION_LABEL[value]) : t("requests.allObservations")}
              </option>
            ))}
          </select>
          <Button variant="primary" size="sm" type="submit">
            {t("common.apply")}
          </Button>
          <Button variant="ghost" size="sm" type="button" onClick={resetFilters}>
            {t("common.reset")}
          </Button>
        </form>

        <div className="flex flex-wrap items-center gap-2 border-b border-border-subtle px-3 py-2">
          <span className="inline-flex items-center gap-1 text-label text-faint uppercase">
            <Filter size={12} aria-hidden="true" />
            {t("requests.facets")}
          </span>
          {OBSERVATION_OPTIONS.filter(Boolean).map((value) => (
            <button
              key={value}
              type="button"
              onClick={() => setObservation(observation === value ? "" : value)}
              className={cn(
                "cursor-pointer rounded-pill border px-2 py-0.5 text-xs transition-colors",
                observation === value
                  ? "border-brand-border bg-brand-soft text-brand-strong"
                  : "border-border-subtle text-muted-foreground hover:border-border-strong hover:text-foreground",
              )}
            >
              {t(OBSERVATION_LABEL[value])}
            </button>
          ))}
          <button
            type="button"
            onClick={() => setFailOnly((value) => !value)}
            className={cn(
              "cursor-pointer rounded-pill border px-2 py-0.5 text-xs transition-colors",
              failOnly ? "border-danger-border bg-danger-soft text-danger-strong" : "border-border-subtle text-muted-foreground hover:border-border-strong hover:text-foreground",
            )}
          >
            {t("requests.failOnly")}
          </button>
        </div>

        {error ? <div className="p-4"><EmptyState title={t("requests.loadError")} detail={error} tone="danger" /></div> : null}
        {loading && !data ? <div className="p-4"><EmptyState title={t("requests.loading")} detail={t("requests.loadingDetail")} /></div> : null}

        <div tabIndex={0} onKeyDown={onKeyDown} className="h-[560px] p-3 outline-none focus-visible:ring-2 focus-visible:ring-ring">
          <DataTable
            ariaLabel={t("requests.recentTitle")}
            columns={columns}
            rows={rows}
            rowHeight={40}
            selectedId={activeId}
            getRowId={(item) => String(item.id || item.trace_id)}
            onRowClick={(item) => {
              setActiveId(String(item.id || item.trace_id));
              setSelected(item);
            }}
            empty={<EmptyState title={t("requests.noFound")} detail={t("requests.noFoundDetail")} compact />}
          />
        </div>
      </Panel>

      <Sheet open={Boolean(selected)} onOpenChange={(open) => (!open ? setSelected(null) : null)} title={selected ? selected.model || "trace" : ""}>
        {selected ? (
          <>
            <SheetSection>
              <SheetSectionTitle>{t("requests.inspector")}</SheetSectionTitle>
              <dl className="grid grid-cols-2 gap-x-4 gap-y-2 text-sm">
                <dt className="text-faint">{t("common.status")}</dt>
                <dd>
                  <Badge tone={selected.status_code < 200 || selected.status_code >= 300 ? "danger" : "success"}>{selected.status_code ?? "—"}</Badge>
                </dd>
                <dt className="text-faint">{t("live.duration")}</dt>
                <dd className="tabular-nums">{formatDuration(selected.duration_ms ?? 0)}</dd>
                <dt className="text-faint">{t("common.avgTtft")}</dt>
                <dd className="tabular-nums">{formatDuration(selected.ttft_ms ?? 0)}</dd>
                <dt className="text-faint">{t("common.tokens")}</dt>
                <dd className="tabular-nums">{formatTokenCount(selected.total_tokens ?? 0)}</dd>
                <dt className="text-faint">{t("live.endpoint")}</dt>
                <dd>{formatEndpointTag(selected.endpoint)}</dd>
                <dt className="text-faint">{t("nav.providers")}</dt>
                <dd>{formatProviderTag(selected.provider)}</dd>
                <dt className="text-faint">{t("traffic.tabSessions")}</dt>
                <dd className="truncate">{selected.session_id || "—"}</dd>
                <dt className="text-faint">{t("live.time")}</dt>
                <dd className="tabular-nums">{formatDateTime(selected.recorded_at)}</dd>
                {selected.failure_reason ? (
                  <>
                    <dt className="text-faint">{t("requests.failureReason")}</dt>
                    <dd className="text-danger">{formatFailureReason(selected.failure_reason)}</dd>
                  </>
                ) : null}
              </dl>
            </SheetSection>
            <SheetSection>
              <SheetSectionTitle>trace</SheetSectionTitle>
              <p className="font-mono text-xs break-all text-muted-foreground">{selected.trace_id || selected.id}</p>
              <div className="mt-3 flex flex-wrap gap-2">
                <Button
                  variant="primary"
                  size="sm"
                  onClick={() => navigate(buildTraceLink(selected.trace_id || selected.id, "requests"))}
                >
                  {t("requests.openTrace")}
                </Button>
                <Button
                  variant="ghost"
                  size="sm"
                  onClick={async () => {
                    const ok = await copyText(String(selected.trace_id || selected.id || ""));
                    if (ok) toast.success(t("common.copied"));
                    else toast.error(t("common.copyFailed"));
                  }}
                >
                  {t("common.copy")}
                </Button>
              </div>
            </SheetSection>
          </>
        ) : null}
      </Sheet>
    </>
  );
}
