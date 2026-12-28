import { Download, Eye, Layers, Route } from "lucide-react";
import type { CSSProperties, ReactNode, Ref } from "react";
import { Link, useLocation, useSearchParams } from "react-router-dom";
import { InlineTag, LatencyMetric, MiniToken } from "@/components/patterns/badges";
import { Button } from "@/components/ui/button";
import { apiPaths } from "@/lib/api";
import type { TraceAudit } from "@/lib/api/schemas";
import { harnessBadgeLabel, harnessFilterHref, harnessTooltip } from "@/lib/harness";
import { useI18n } from "@/lib/i18n";
import {
  buildModelLink,
  buildTraceLink,
  buildUpstreamLink,
  formatCacheRate,
  formatDateTime,
  formatDuration,
  formatEndpointTag,
  formatProviderTag,
  formatRate,
  formatRawCacheRate,
  formatRawDuration,
  formatRawNumber,
  formatRawRate,
  generationTokensPerSecond,
  normalizeListWindow,
  prefillTokensPerSecond,
} from "@/lib/monitor";
import { cn } from "@/lib/utils";
import { type FailureGroup, PREVIEW_TITLE_LIMIT, previewText, sessionsPath, type TokenCounts, type TraceRowItem } from "./traceRowModel";

/** i18next's translate function, as the i18n provider hands it out. */
type Translate = (key: string, values?: Record<string, unknown>) => string;

/*
 * The request row, laid out as the new console's table (PR #147): time,
 * request, session, speed, tokens, route and actions on one desktop line, and
 * a compact stacked reading below the container threshold.
 *
 * The legacy row carried more than the reference table did - status code, the
 * harness/audit/observation tags, failure grouping, the upstream child rows,
 * the user-message preview and all nine metric chips - so they all stay here.
 * The legacy class tokens (`trace-row`, `trace-tag-group`, `trace-subline`,
 * `trace-metric-stack`, `latency-metric-stack`, ...) stay on their elements:
 * the smoke suite queries them and the overview's attention panels address the
 * rows through them.
 *
 * The breakpoint is a container query rather than a viewport one because the
 * same table is rendered both full-width and inside the overview's half-width
 * attention column. Below it a row reads as a small stack: time and session on
 * top, then the request, the chips and the actions.
 */
/*
 * The desktop tracks are fixed at the reference widths so the header grid and
 * every row grid resolve to the same column starts; a content-sized `auto`
 * track used to make them disagree. The narrow desktop tier keeps the old
 * proportions, the 1440px target tier applies the reviewed widths, and the
 * widest tier lets speed and route grow again so four latency chips fit on one
 * line on large monitors.
 */
const TRACE_DESKTOP_COLUMNS = [
  "@min-[860px]:grid-cols-[minmax(56px,0.96fr)_minmax(120px,1.6fr)_minmax(48px,0.64fr)_minmax(140px,2fr)_236px_minmax(72px,1.15fr)_var(--trace-actions-w,80px)]",
  "@min-[1040px]:grid-cols-[96px_160px_64px_200px_236px_minmax(0,1fr)_var(--trace-actions-w,80px)]",
  "@min-[1520px]:grid-cols-[96px_160px_64px_minmax(200px,2.25fr)_236px_minmax(120px,1.15fr)_var(--trace-actions-w,80px)]",
].join(" ");

export const TRACE_TABLE_COLUMNS = TRACE_DESKTOP_COLUMNS;

export const TRACE_ROW_GRID = cn(
  "trace-row-grid grid min-w-0 grid-cols-2 items-start gap-x-3 gap-y-2",
  "[grid-template-areas:'time_session'_'main_main'_'metrics_metrics'_'tokens_tokens'_'route_actions']",
  "@min-[860px]:items-center @min-[860px]:gap-x-2.5 @min-[860px]:gap-y-2.5 @min-[860px]:[grid-template-areas:none]",
  TRACE_DESKTOP_COLUMNS,
);

// `tabular-nums` is inherited, so every count, timestamp, id and rate in the
// row lines up even where a child component does not set it itself. The
// tighter vertical padding keeps the two-line row under the 96px target.
const ROW = "trace-row block min-w-0 border-t-0 border-b border-border-subtle px-4 py-2 last:border-b-0 hover:bg-accent/40 tabular-nums";
const ROW_FAILED = "trace-row-failed bg-danger-soft/30";
/*
 * A grouped child is indented behind its parent and marked with a rail, the
 * same sign the `trace-child-rail` gives an upstream call inside a row.
 */
const ROW_GROUPED =
  "trace-row-grouped-child relative pl-10 before:absolute before:inset-y-0 before:left-4 before:w-0.5 before:bg-warning-border before:content-['']";
const TIME = "trace-time min-w-0 [grid-area:time] @min-[860px]:[grid-area:auto]";
const MAIN = "trace-main min-w-0 [grid-area:main] @min-[860px]:[grid-area:auto]";
const SESSION = "trace-session min-w-0 [grid-area:session] @min-[860px]:[grid-area:auto]";
const LATENCY_STACK =
  "latency-metric-stack flex min-w-0 flex-wrap items-center gap-x-1 gap-y-1 [grid-area:metrics] @min-[860px]:[grid-area:auto] [&_.latency-metric]:min-h-6 [&_.latency-metric]:gap-1 [&_.latency-metric]:px-1.5";
// Two fixed rows: input/output/total above, cached/cache-rate below. The
// compact chip metrics let three tokens fit inside 232px at any token value, so
// the cell can never reflow into a third line.
const TOKEN_STACK =
  "trace-token-stack flex min-w-[232px] flex-col gap-y-1 [grid-area:tokens] @min-[860px]:[grid-area:auto] [&_.mini-token]:min-h-6 [&_.mini-token]:gap-1 [&_.mini-token]:px-1.5 [&_.mini-token_strong]:text-xs";
const TOKEN_ROW = "token-inline-row flex min-w-0 flex-nowrap items-center gap-1";
const ROUTE = "trace-route min-w-0 [grid-area:route] @min-[860px]:[grid-area:auto]";
const ACTIONS =
  "action-group trace-row-actions flex min-w-0 flex-wrap items-center justify-center gap-2 [grid-area:actions] @min-[860px]:[grid-area:auto]";
const TITLE_ROW = "trace-title-row flex min-w-0 flex-wrap items-center gap-2";
const MODEL_NAME = "trace-model-name block max-w-full min-w-0 truncate text-sm font-semibold text-foreground";
const TAG_ROW = "trace-tag-group flex flex-wrap items-center gap-1.5";
const SUBLINE = "trace-subline inline-block text-xs leading-relaxed tabular-nums text-muted-foreground";
// The preview is its own full-width line under the grid; `line-clamp-1` is what
// bounds it now instead of a 160-character slice that ended mid-row.
const PREVIEW =
  "trace-preview m-0 mt-1 line-clamp-1 w-full min-w-0 overflow-hidden text-xs leading-relaxed text-faint [overflow-wrap:anywhere]";
const CHILD_RAIL = "trace-child-rail h-3.5 w-3.5 shrink-0 rounded-bl-[5px] border-b-2 border-l-2 border-warning-border";
const ROUTE_CHIP =
  "trace-route-upstream inline-flex max-w-full min-w-0 items-center truncate rounded-md border border-success-border bg-success-soft px-1.5 text-caption font-medium text-success-strong hover:underline";
const ROUTE_PROVIDER_CHIP =
  "trace-route-provider-chip inline-flex max-w-full min-w-0 items-center truncate rounded-md border border-border-subtle bg-secondary px-1.5 text-caption font-medium text-muted-foreground hover:underline";

export type TraceRowProps = {
  item: TraceRowItem;
  fromView?: string;
  fromSessionID?: string;
  focusFailures?: boolean;
  groupedChild?: boolean;
  childRole?: string;
  /** Set by a virtualized table so the row can be measured and positioned. */
  articleRef?: Ref<HTMLElement>;
  style?: CSSProperties;
  dataIndex?: number;
};

export function TraceRow({
  item,
  fromView = "",
  fromSessionID = "",
  focusFailures = false,
  groupedChild = false,
  childRole = "",
  articleRef,
  style,
  dataIndex,
}: TraceRowProps) {
  const { t } = useI18n();
  const [searchParams] = useSearchParams();
  const windowValue = normalizeListWindow(searchParams.get("window") ?? undefined);
  const failed = item.status_code < 200 || item.status_code >= 300;
  const focus = focusFailures && failed ? "failure" : "";
  const upstreamCallCount = Number(item.upstream_call_count || 0);
  // Computed once each: the chip shows the compacted rate and the tooltip the
  // raw one, and both must come from the same number.
  const prefillRate = prefillTokensPerSecond(item.prompt_tokens, item.ttft_ms, item.duration_ms, item.is_stream);
  const generationRate = generationTokensPerSecond(item.completion_tokens, item.duration_ms, item.ttft_ms, item.is_stream);
  const preview = previewText(item, PREVIEW_TITLE_LIMIT);

  return (
    <article
      ref={articleRef}
      style={style}
      data-index={dataIndex}
      data-slot="trace-row"
      className={cn(ROW, failed && ROW_FAILED, groupedChild && ROW_GROUPED)}
    >
      <div className={TRACE_ROW_GRID}>
        <div className={TIME}>
          <span className={SUBLINE} title={formatDateTime(item.recorded_at)}>
            {formatDateTime(item.recorded_at)}
          </span>
          <span className="trace-method mt-0.5 block text-label font-medium tracking-[0.06em] uppercase text-faint">
            {item.method || "POST"}
          </span>
        </div>

        <div className={MAIN}>
          <div className={TITLE_ROW}>
            {childRole === "upstream" ? <span className={CHILD_RAIL} aria-hidden="true" /> : null}
            <ModelName item={item} windowValue={windowValue} />
            <strong
              className={cn(
                "trace-status text-sm font-semibold tabular-nums",
                failed ? "status-err text-danger" : "status-ok text-success",
              )}
            >
              {item.status_code}
            </strong>
          </div>
          <div className={cn(TAG_ROW, "mt-1.5")}>
            {childRole === "upstream" ? (
              <InlineTag title={undefined} tone="gold">
                {t("requests.childTag")}
              </InlineTag>
            ) : null}
            {/* An upstream child exchange was sent by the proxy, not by a
                client harness, so the classification only belongs on the
                client row. */}
            {childRole === "upstream" ? null : <HarnessTag item={item} />}
            {noteworthyExchange(item) ? <ExchangeTag item={item} /> : null}
            <InlineTag title={undefined} tone="accent">
              {formatEndpointTag(item.endpoint || item.operation)}
            </InlineTag>
            {!groupedChild && upstreamCallCount > 1 ? (
              <InlineTag title={undefined} tone="gold">
                {upstreamCallCount} child
              </InlineTag>
            ) : null}
            {item.is_stream ? (
              <InlineTag title={undefined} tone="gold">
                stream
              </InlineTag>
            ) : null}
            <AuditTag audit={item.audit} />
            {item.observation?.status && String(item.observation.status).toLowerCase() !== "parsed" ? (
              <InlineTag title={undefined} tone={observationTone(item.observation?.status)}>
                {formatObservationStatus(item.observation?.status, t)}
              </InlineTag>
            ) : null}
          </div>
        </div>

        <div className={SESSION}>
          <SessionLink item={item} />
        </div>

        <div className={LATENCY_STACK}>
          {/* Both durations intentionally use the compact `formatDuration`
              (no `precise` suffix): the exact milliseconds stay in the chip
              tooltip, and mixing the two forms made neighboring rows read as
              inconsistent precision. */}
          <MetricChip label={t("metric.totalDuration")} raw={formatRawDuration(item.duration_ms)}>
            <LatencyMetric
              label={t("metric.totalDuration")}
              value={formatDuration(item.duration_ms)}
              raw={formatRawDuration(item.duration_ms)}
              icon="duration"
            />
          </MetricChip>
          <MetricChip label={t("metric.ttft")} raw={formatRawDuration(item.ttft_ms)}>
            <LatencyMetric
              label={t("metric.ttft")}
              value={formatDuration(item.ttft_ms)}
              raw={formatRawDuration(item.ttft_ms)}
              icon="ttft"
            />
          </MetricChip>
          <MetricChip label={t("metric.prefillSpeed")} raw={formatRawRate(prefillRate)}>
            <LatencyMetric label={t("metric.prefillSpeed")} value={formatRate(prefillRate)} raw={formatRawRate(prefillRate)} icon="pp" />
          </MetricChip>
          <MetricChip label={t("metric.generationSpeed")} raw={formatRawRate(generationRate)}>
            <LatencyMetric
              label={t("metric.generationSpeed")}
              value={formatRate(generationRate)}
              raw={formatRawRate(generationRate)}
              icon="tg"
            />
          </MetricChip>
        </div>

        <TokenMetrics item={item} />

        <RouteCell item={item} windowValue={windowValue} />

        <RowActions item={item} fromView={fromView} fromSessionID={fromSessionID} focus={focus} />
      </div>

      {preview ? (
        <p className={PREVIEW} title={preview}>
          {preview}
        </p>
      ) : null}
    </article>
  );
}

/** The failure group replaces several failed rows of one session; its counters are their sum. */
export function FailureGroupRow({
  group,
  isOpen,
  onToggle,
  articleRef,
  style,
  dataIndex,
}: {
  group: FailureGroup;
  isOpen: boolean;
  onToggle: () => void;
  articleRef?: Ref<HTMLElement>;
  style?: CSSProperties;
  dataIndex?: number;
}) {
  const { t } = useI18n();
  const first = group.items[0];
  return (
    <article
      ref={articleRef}
      style={style}
      data-index={dataIndex}
      data-slot="trace-row"
      data-group="failure"
      className={cn(ROW, ROW_FAILED, "trace-row-group")}
    >
      <div className={TRACE_ROW_GRID}>
        <div className={TIME}>
          <span className={SUBLINE}>
            {formatDateTime(group.firstSeen)} – {formatDateTime(group.lastSeen)}
          </span>
        </div>

        <div className={MAIN}>
          <div className={TITLE_ROW}>
            <strong className={MODEL_NAME}>{first?.model || "unknown-model"}</strong>
            <strong className={cn("trace-status text-sm font-semibold tabular-nums", "status-err text-danger")}>{group.statusCode}</strong>
          </div>
          <div className={cn(TAG_ROW, "mt-1.5")}>
            <InlineTag title={undefined} tone="danger">
              {t("requests.failures", { count: group.count })}
            </InlineTag>
            <InlineTag title={undefined} tone="accent">
              {formatEndpointTag(first?.endpoint || first?.operation)}
            </InlineTag>
            <InlineTag title={undefined}>{formatProviderTag(first?.provider)}</InlineTag>
            {first?.is_stream ? (
              <InlineTag title={undefined} tone="gold">
                stream
              </InlineTag>
            ) : null}
          </div>
        </div>

        <div className={SESSION}>
          {group.sessionID ? (
            <Link
              className="trace-session-link mono block max-w-full truncate font-mono text-xs text-brand-strong hover:underline"
              to={`/sessions/${encodeURIComponent(group.sessionID)}`}
              title={`${t("sessions.title")} ${group.sessionID}`}
            >
              {group.sessionID}
            </Link>
          ) : (
            <span className="text-xs text-faint">—</span>
          )}
        </div>

        <div className={LATENCY_STACK}>
          <MetricChip label={t("metric.combinedDuration")} raw={formatRawDuration(group.totalDuration)}>
            <LatencyMetric
              label={t("metric.combinedDuration")}
              value={formatDuration(group.totalDuration)}
              raw={formatRawDuration(group.totalDuration)}
              icon="duration"
            />
          </MetricChip>
          <MetricChip label={t("metric.averageDuration")} raw={formatRawDuration(group.avgDuration)}>
            <LatencyMetric
              label={t("metric.averageDuration")}
              value={formatDuration(group.avgDuration)}
              raw={formatRawDuration(group.avgDuration)}
              icon="avg"
            />
          </MetricChip>
        </div>

        <TokenMetrics item={group} />

        <div className={ROUTE}>
          {first?.selected_upstream_id ? (
            <span className="trace-route-upstream inline-flex max-w-full min-w-0 items-center truncate rounded-md border border-success-border bg-success-soft px-1.5 text-caption font-medium text-success-strong">
              <span className="min-w-0 truncate">
                {first.selected_upstream_provider_preset || compactUpstreamID(first.selected_upstream_id)}
              </span>
            </span>
          ) : first?.provider ? (
            <span className={ROUTE_PROVIDER_CHIP}>
              <span className="min-w-0 truncate">{formatProviderTag(first.provider)}</span>
            </span>
          ) : (
            <span className="text-xs text-faint">—</span>
          )}
        </div>

        <div className={ACTIONS}>
          <Button variant="ghost" type="button" size="sm" onClick={onToggle}>
            {isOpen ? t("requests.collapse") : t("requests.expand")}
          </Button>
        </div>
      </div>
    </article>
  );
}

function ModelName({ item, windowValue }: { item: TraceRowItem; windowValue: string }) {
  if (!item.model) {
    return <strong className={MODEL_NAME}>unknown-model</strong>;
  }
  return (
    <Link className={cn(MODEL_NAME, "hover:underline")} to={buildModelLink(item.model, windowValue)} title={item.model}>
      {item.model}
    </Link>
  );
}

function SessionLink({ item }: { item: TraceRowItem }) {
  const { t } = useI18n();
  const path = sessionsPath(item);
  if (!path) {
    return <span className="text-xs text-faint">—</span>;
  }
  return (
    <Link
      className="trace-session-link mono block max-w-full truncate font-mono text-xs text-brand-strong hover:underline"
      to={path}
      title={`${t("sessions.title")} ${item.session_id}`}
    >
      {item.session_id}
    </Link>
  );
}

/*
 * The route column: where the request went, as a link to the upstream/detail,
 * the channel search filtered by the provider, and the routing page. The
 * legacy row carried this as tags inside the request cell; the table gives it
 * its own column without dropping any of the three destinations.
 */
function RouteCell({ item, windowValue }: { item: TraceRowItem; windowValue: string }) {
  const { t } = useI18n();
  const id = String(item.selected_upstream_id || "").trim();
  const preset = String(item.selected_upstream_provider_preset || "").trim();
  const provider = item.provider ? formatProviderTag(item.provider) : "";
  const upstream = preset || compactUpstreamID(id);
  const redundant = Boolean(provider) && upstream.toLowerCase().startsWith(provider.toLowerCase());
  const channelHref = item.provider ? `/channels?q=${encodeURIComponent(item.provider)}` : "";
  return (
    <div className={ROUTE}>
      {id ? (
        <Link
          className={ROUTE_CHIP}
          to={buildUpstreamLink(id, windowValue, item.model)}
          title={[item.provider, id].filter(Boolean).join(" · ")}
        >
          <span className="min-w-0 truncate">{redundant ? upstream : provider ? `${provider} · ${upstream}` : upstream}</span>
        </Link>
      ) : provider ? (
        <Link className={ROUTE_PROVIDER_CHIP} to={channelHref} title={`${t("sessions.provider")}: ${provider}`}>
          <span className="min-w-0 truncate">{provider}</span>
        </Link>
      ) : (
        <span className="text-xs text-faint">—</span>
      )}
      {id ? (
        <div className="trace-route-links mt-1 flex min-w-0 flex-wrap items-center gap-x-2 gap-y-0.5 text-label text-muted-foreground">
          {provider ? (
            <Link
              className="trace-route-channel min-w-0 truncate hover:text-foreground hover:underline"
              to={channelHref}
              title={`${t("sessions.provider")}: ${provider}`}
            >
              {provider}
            </Link>
          ) : null}
          <Link
            className="trace-route-routing inline-flex min-w-0 items-center gap-1 hover:text-foreground hover:underline"
            to="/routing"
            title={t("nav.routing")}
          >
            <Route size={11} aria-hidden="true" />
            {t("nav.routing")}
          </Link>
        </div>
      ) : null}
    </div>
  );
}

// The client harness tag is the one chip in a row that navigates: filtering the
// list by the classification is the action the badge invites. The anchor wraps
// the pill so the whole tag is clickable, keeps the drawing from InlineTag, and
// is a real link, so the filtered view can be opened in a new tab or bookmarked.
// The visible label carries the display name and version; the canonical id,
// kind, confidence and capability tags that do not fit stay in the tooltip.
function HarnessTag({ item }: { item: TraceRowItem }) {
  const { t } = useI18n();
  const location = useLocation();
  const label = harnessBadgeLabel(item);
  if (!label) {
    return null;
  }
  return (
    <Link
      className="harness-tag-link inline-flex max-w-full min-w-0"
      to={harnessFilterHref("/traces", location.search, item.client_harness)}
      title={harnessTooltip(item, t)}
      aria-label={`${label} · ${t("requests.harnessFilter")}`}
    >
      <InlineTag title={undefined} tone="accent">
        {label}
      </InlineTag>
    </Link>
  );
}

function AuditTag({ audit }: { audit?: TraceAudit }) {
  const { t } = useI18n();
  const total = Number(audit?.total || 0);
  // A row without audit events carries no tag; the guard also narrows `audit`
  // so the counters below are read off a present object.
  if (!total || !audit) {
    return null;
  }
  // Red only when the events include personal data or a credential. A trace
  // whose only findings are refusals or tool errors still gets the count, but
  // in the warning tone, so red stays a signal worth stopping on.
  const sensitive = Number(audit.sensitive || 0);
  const parts = [
    Number(audit.pii || 0) ? t("requests.auditPII", { count: audit.pii }) : "",
    Number(audit.credential || 0) ? t("requests.auditCredential", { count: audit.credential }) : "",
    Number(audit.other || 0) ? t("requests.auditOther", { count: audit.other }) : "",
    Number(audit.masked || 0) ? t("requests.auditMasked", { count: audit.masked }) : "",
    Number(audit.findings || 0) ? t("requests.auditFindings", { count: audit.findings }) : "",
  ].filter(Boolean);
  return (
    <span className="inline-flex min-w-0" title={parts.join(" · ")}>
      <InlineTag title={undefined} tone={sensitive ? "danger" : "gold"}>
        {t("requests.auditTag", { count: total })}
      </InlineTag>
    </span>
  );
}

function ExchangeTag({ item }: { item: TraceRowItem }) {
  const kind = String(item.exchange_kind || "").trim();
  const role = String(item.exchange_role || "").trim();
  if (!kind && !role) {
    return <InlineTag title={undefined}>client</InlineTag>;
  }
  const label = exchangeLabel(role || kind);
  const tone = kind === "model" ? "gold" : kind === "entry" ? "green" : "default";
  return (
    <InlineTag title={undefined} tone={tone}>
      {label}
    </InlineTag>
  );
}

function exchangeLabel(value = "") {
  switch (String(value || "").trim()) {
    case "primary_model_call":
      return "Model";
    case "client_request":
      return "Request";
    case "upstream_model_call":
    case "model_call":
      return "Model";
    case "model":
      return "Model";
    case "entry":
      return "Request";
    default:
      return value || "Request";
  }
}

// The exchange role only earns a tag when it is not the default one. Every row
// in this list is the client's request unless it is an upstream call shown
// underneath one, and those already carry the child tag and the rail.
function noteworthyExchange(item: TraceRowItem) {
  const kind = String(item.exchange_kind || "").trim();
  const role = String(item.exchange_role || "").trim();
  if (!kind && !role) {
    return false;
  }
  const label = exchangeLabel(role || kind);
  return label !== "Request" && label !== "client";
}

function compactUpstreamID(value = "") {
  if (/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i.test(value)) {
    return "upstream";
  }
  if (value.length > 18) {
    return `${value.slice(0, 10)}...`;
  }
  return value || "upstream";
}

function formatObservationStatus(status = "", t: Translate = (key) => key) {
  switch (String(status || "").toLowerCase()) {
    case "parsed":
      return t("requests.parsed");
    case "failed":
      return t("requests.parseFailed");
    case "queued":
      return t("requests.parseQueued");
    case "running":
      return t("requests.parseRunning");
    default:
      return t("requests.unparsed");
  }
}

function observationTone(status = "") {
  switch (String(status || "").toLowerCase()) {
    case "parsed":
      return "green";
    case "failed":
      return "danger";
    case "queued":
    case "running":
      return "gold";
    default:
      return "default";
  }
}

function TokenMetrics({ item }: { item: TokenCounts }) {
  const { t } = useI18n();
  const rawCount = (value: number | undefined) => (typeof value === "number" ? formatRawNumber(value) : "");
  const cacheRate = formatCacheRate(item.cached_tokens, item.total_tokens);
  const cacheRateRaw = formatRawCacheRate(item.cached_tokens, item.total_tokens);
  return (
    <div className={TOKEN_STACK}>
      <div className={TOKEN_ROW}>
        <MetricChip label={t("metric.inputTokens")} raw={rawCount(item.prompt_tokens)}>
          <MiniToken metric={t("metric.inputTokens")} value={item.prompt_tokens ?? ""} tone="accent" icon="input" />
        </MetricChip>
        <MetricChip label={t("metric.outputTokens")} raw={rawCount(item.completion_tokens)}>
          <MiniToken metric={t("metric.outputTokens")} value={item.completion_tokens ?? ""} tone="green" icon="output" />
        </MetricChip>
        <MetricChip label={t("metric.totalTokens")} raw={rawCount(item.total_tokens)}>
          <MiniToken metric={t("metric.totalTokens")} value={item.total_tokens ?? ""} tone="default" icon="total" />
        </MetricChip>
      </div>
      <div className={TOKEN_ROW}>
        <MetricChip label={t("metric.cachedTokens")} raw={rawCount(item.cached_tokens)}>
          <MiniToken metric={t("metric.cachedTokens")} value={item.cached_tokens ?? ""} tone="gold" icon="cached" />
        </MetricChip>
        <MetricChip label={t("metric.cacheRate")} raw={cacheRateRaw}>
          <MiniToken metric={t("metric.cacheRate")} value={cacheRate} raw={cacheRateRaw} tone="gold" icon="percent" />
        </MetricChip>
      </div>
    </div>
  );
}

/*
 * A metric chip is icon plus number; the glyph alone is not a readable label.
 * `role="img"` with an aria-label built from the same `label · raw` string as
 * the chip's tooltip gives every chip one accessible name while keeping the
 * icon and the hover tooltip intact.
 */
function MetricChip({ label, raw = "", children }: { label: string; raw?: string; children: ReactNode }) {
  return (
    <span role="img" aria-label={raw ? `${label} · ${raw}` : label} className="inline-flex min-w-0 shrink-0">
      {children}
    </span>
  );
}

function RowActions({
  item,
  fromView = "",
  fromSessionID = "",
  focus = "",
}: {
  item: TraceRowItem;
  fromView?: string;
  fromSessionID?: string;
  focus?: string;
}) {
  const { t } = useI18n();
  const itemID = item.id || item.trace_id;
  return (
    <div className={ACTIONS}>
      {item.session_id ? (
        <Button asChild variant="default" size="icon">
          <Link
            to={`/sessions/${encodeURIComponent(item.session_id)}`}
            title={t("requests.viewSession")}
            aria-label={t("requests.viewSession")}
          >
            <Layers size={16} aria-hidden="true" />
          </Link>
        </Button>
      ) : null}
      {fromSessionID ? (
        <Button asChild variant="ghost" size="sm">
          <Link to={buildTraceLink(itemID, fromView, fromSessionID, "request", focus === "failure" ? "timeline_error" : "timeline")}>
            {t("requests.timeline")}
          </Link>
        </Button>
      ) : null}
      {fromSessionID ? (
        <Button asChild variant="ghost" size="sm">
          <Link to={buildTraceLink(itemID, fromView, fromSessionID, "raw", focus === "failure" ? "response" : focus)}>
            {t("requests.raw")}
          </Link>
        </Button>
      ) : null}
      <Button asChild variant="default" size="icon">
        <Link
          to={buildTraceLink(itemID, fromView, fromSessionID, "", focus)}
          title={t("requests.viewTrace")}
          aria-label={t("requests.viewTrace")}
        >
          <Eye size={16} aria-hidden="true" />
        </Link>
      </Button>
      <Button asChild variant="default" size="icon">
        <a href={apiPaths.traceDownload(itemID)} title={t("requests.downloadTrace")} aria-label={t("requests.downloadTrace")}>
          <Download size={16} aria-hidden="true" />
        </a>
      </Button>
    </div>
  );
}
