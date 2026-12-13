import { useDeferredValue, useMemo, useState } from "react";
import { EmptyState } from "@/components/patterns/empty-state";
import { Panel } from "@/components/patterns/panel";
import { SkeletonText } from "@/components/patterns/skeleton";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { SegmentedControl, SegmentedControlItem } from "@/components/ui/segmented-control";
import { useJSON } from "@/hooks/useJSON";
import { apiPaths, downloadBlob } from "@/lib/api";
import { formatBytes } from "@/lib/format";
import { useI18n } from "@/lib/i18n";
import { ProtocolTree, type ProtocolTreeNode } from "../ProtocolTree";
import type { TraceTabProps } from "../TraceDetailPage";

/*
 * The raw tab (Task 3.1 skeleton; streaming, search and download land in Task
 * 3.5).
 *
 * The legacy page gave the recorded HTTP bytes and the parsed protocol tree
 * their own tabs. They are two readings of one exchange, so they share this
 * panel and switch in place; the protocol half is fetched only when the reader
 * asks for it, which is what keeps the default view to one request.
 */

type RawProtocolPayload = {
  request_protocol?: string;
  response_protocol?: string;
  truncated?: boolean;
  limit_bytes?: number;
  size_bytes?: number;
};

type ObservationPayload = {
  request_tree?: ProtocolTreeNode[];
  response_tree?: ProtocolTreeNode[];
};

export default function RawTab({ traceID }: TraceTabProps) {
  const { t } = useI18n();
  const [view, setView] = useState<"body" | "protocol">("body");
  const raw = useJSON<RawProtocolPayload>(traceID ? apiPaths.traceRaw(traceID) : null, [traceID]);
  // Parked until the protocol view is selected: a body read must not pay for
  // the parse tree, and the query cache means switching back is free.
  const observation = useJSON<ObservationPayload>(traceID && view === "protocol" ? apiPaths.traceObservation(traceID) : null, [traceID]);

  const [query, setQuery] = useState("");
  const deferredQuery = useDeferredValue(query);
  const [downloading, setDownloading] = useState(false);
  const download = async () => {
    if (!traceID || downloading) return;
    setDownloading(true);
    try {
      const blob = await downloadBlob(apiPaths.traceDownload(traceID));
      const url = window.URL.createObjectURL(blob);
      const link = document.createElement("a");
      link.href = url;
      link.download = `${traceID}.http`;
      document.body.appendChild(link);
      link.click();
      link.remove();
      window.URL.revokeObjectURL(url);
    } finally {
      setDownloading(false);
    }
  };

  const requestTree = observation.data?.request_tree ?? [];
  const responseTree = observation.data?.response_tree ?? [];
  const hasParsedTrees = requestTree.length > 0 || responseTree.length > 0;

  return (
    <Panel
      title={t("traceDetail.requestAndResponse")}
      actions={
        <div className="flex flex-wrap items-center gap-2">
          {view === "body" ? (
            <Input
              value={query}
              onChange={(event) => setQuery(event.target.value)}
              placeholder={t("common.search")}
              aria-label={t("common.search")}
              className="h-8 w-40"
            />
          ) : null}
          <Button variant="default" size="sm" onClick={download} disabled={!traceID || downloading}>
            {t("traceDetail.downloadHttp")}
          </Button>
          <SegmentedControl
            value={view}
            aria-label={t("common.pageSections")}
            onValueChange={(next: string) => setView(next === "protocol" ? "protocol" : "body")}
          >
            <SegmentedControlItem value="body" active={view === "body"}>
              {t("traceDetail.requestResponseBody")}
            </SegmentedControlItem>
            <SegmentedControlItem value="protocol" active={view === "protocol"}>
              {t("audit.protocol")}
            </SegmentedControlItem>
          </SegmentedControl>
        </div>
      }
    >
      {view === "body" ? (
        <BodyView raw={raw} query={deferredQuery} />
      ) : observation.error ? (
        <EmptyState title={t("traceDetail.protocolUnavailable")} detail={observation.error} tone="danger" />
      ) : observation.loading && !observation.data ? (
        <SkeletonText lines={8} />
      ) : !hasParsedTrees ? (
        <EmptyState title={t("traceDetail.noProtocolObservation")} detail={t("traceDetail.noProtocolObservationDetail")} />
      ) : (
        <div className="grid grid-cols-1 items-start gap-4 md:grid-cols-2">
          <section className="flex min-w-0 flex-col gap-2">
            <h3 className="m-0 text-label font-semibold tracking-[0.08em] uppercase text-faint">{t("traceDetail.request")}</h3>
            <ProtocolTree nodes={requestTree} t={t} />
          </section>
          <section className="flex min-w-0 flex-col gap-2">
            <h3 className="m-0 text-label font-semibold tracking-[0.08em] uppercase text-faint">{t("traceDetail.response")}</h3>
            <ProtocolTree nodes={responseTree} t={t} />
          </section>
        </div>
      )}
    </Panel>
  );
}

function BodyView({ raw, query }: { raw: ReturnType<typeof useJSON<RawProtocolPayload>>; query: string }) {
  const { t } = useI18n();
  if (raw.error) {
    return <EmptyState title={t("traceDetail.loadRawError")} detail={raw.error} tone="danger" />;
  }
  if (raw.loading && !raw.data) {
    return <SkeletonText lines={8} />;
  }
  return (
    <div className="flex flex-col gap-3">
      {raw.data?.truncated ? (
        <p className="m-0 rounded-md border border-warning-border bg-warning-soft px-3 py-2 text-xs text-warning-strong">
          {t("traceDetail.truncatedHint")}
          {raw.data.size_bytes ? ` (${formatBytes(raw.data.size_bytes)} > ${formatBytes(raw.data.limit_bytes ?? 0)})` : null}
        </p>
      ) : null}
      <div className="grid grid-cols-1 items-start gap-4 md:grid-cols-2">
        <RawSide title={t("traceDetail.request")} value={raw.data?.request_protocol || ""} query={query} />
        <RawSide title={t("traceDetail.response")} value={raw.data?.response_protocol || ""} query={query} />
      </div>
    </div>
  );
}

/** A body longer than this renders as its first slice plus the download hint. */
const RAW_DISPLAY_LIMIT = 200_000;

function RawSide({ title, value, query }: { title: string; value: string; query: string }) {
  const { t } = useI18n();
  const view = useMemo(() => {
    const needle = query.trim().toLowerCase();
    if (!needle) {
      return { text: value.slice(0, RAW_DISPLAY_LIMIT), clipped: value.length > RAW_DISPLAY_LIMIT, matches: 0 };
    }
    const lines = value.split("\n");
    const matches = lines.filter((line) => line.toLowerCase().includes(needle));
    return {
      text: matches.slice(0, 2000).join("\n"),
      clipped: matches.length > 2000,
      matches: matches.length,
    };
  }, [value, query]);
  return (
    <section className="flex min-w-0 flex-col gap-2">
      <h3 className="m-0 text-label font-semibold tracking-[0.08em] uppercase text-faint">
        {title}
        {query.trim() ? <span className="ml-2 normal-case tracking-normal text-faint">{view.matches}</span> : null}
      </h3>
      {value ? (
        <pre
          data-slot="raw-body"
          className="m-0 max-h-[60vh] overflow-auto rounded-md border border-border-subtle bg-input p-3 font-mono text-xs leading-[1.6] break-words whitespace-pre-wrap text-muted-foreground"
        >
          {view.text}
        </pre>
      ) : (
        <EmptyState compact title={t("traceDetail.emptyBody")} />
      )}
      {value && view.clipped ? (
        <p className="m-0 text-xs text-faint">
          {t("traceDetail.rawClipped")} ·{" "}
          <button type="button" className="underline" onClick={() => window.scrollTo(0, 0)}>
            {t("traceDetail.downloadHttp")}
          </button>
        </p>
      ) : null}
    </section>
  );
}
