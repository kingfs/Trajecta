import { useState } from "react";
import { ProtocolTree, type ProtocolTreeNode } from "@/components/monitor/ProtocolTree";
import { EmptyState } from "@/components/patterns/empty-state";
import { Panel } from "@/components/patterns/panel";
import { SkeletonText } from "@/components/patterns/skeleton";
import { SegmentedControl, SegmentedControlItem } from "@/components/ui/segmented-control";
import { useJSON } from "@/hooks/useJSON";
import { apiPaths } from "@/lib/api";
import { useI18n } from "@/lib/i18n";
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

  const requestTree = observation.data?.request_tree ?? [];
  const responseTree = observation.data?.response_tree ?? [];
  const hasParsedTrees = requestTree.length > 0 || responseTree.length > 0;

  return (
    <Panel
      title={t("traceDetail.requestAndResponse")}
      actions={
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
      }
    >
      {view === "body" ? (
        <BodyView raw={raw} />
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

function BodyView({ raw }: { raw: ReturnType<typeof useJSON<RawProtocolPayload>> }) {
  const { t } = useI18n();
  if (raw.error) {
    return <EmptyState title={t("traceDetail.loadRawError")} detail={raw.error} tone="danger" />;
  }
  if (raw.loading && !raw.data) {
    return <SkeletonText lines={8} />;
  }
  return (
    <div className="grid grid-cols-1 items-start gap-4 md:grid-cols-2">
      <RawSide title={t("traceDetail.request")} value={raw.data?.request_protocol || ""} />
      <RawSide title={t("traceDetail.response")} value={raw.data?.response_protocol || ""} />
    </div>
  );
}

function RawSide({ title, value }: { title: string; value: string }) {
  const { t } = useI18n();
  return (
    <section className="flex min-w-0 flex-col gap-2">
      <h3 className="m-0 text-label font-semibold tracking-[0.08em] uppercase text-faint">{title}</h3>
      {value ? (
        <pre className="m-0 max-h-[60vh] overflow-auto rounded-md border border-border-subtle bg-input p-3 font-mono text-xs leading-[1.6] break-words whitespace-pre-wrap text-muted-foreground">
          {value}
        </pre>
      ) : (
        <EmptyState compact title={t("traceDetail.emptyBody")} />
      )}
    </section>
  );
}
