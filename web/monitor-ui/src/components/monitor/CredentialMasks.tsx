/**
 * @deprecated The presentational part is now `entities/mask/CredentialMaskTable` (Task 2.15). This file
 * keeps the legacy wiring until the page batch adopts the entity; it is
 * deleted in Task 2.24.
 */
import { Crosshair } from "lucide-react";
import { type ComponentType, type ReactNode, useState } from "react";
import { useJSON } from "../../hooks/useJSON";
import type { SystemEvent } from "../../lib/api/schemas";
import {
  credentialMaskItems,
  credentialMaskURLForEvent,
  credentialMaskURLForTrace,
  groupCredentialMasks,
  sortCredentialMasks,
} from "../../lib/credentialMasks";
import { EmptyState } from "../patterns/empty-state";
import { Card } from "../ui/card";

/*
 * What stood in for a credential, on the two screens that ask.
 *
 * The event feed's `credential_masked` notice carries no credential bytes by
 * design, so a reader who sees "a key was replaced" had nowhere to go: the
 * events page printed the offsets, and the trace's audit tab listed findings
 * only, because both read surfaces predate `/api/secret-masks`. These two blocks
 * are that missing half. The pair comes from the audit table through the same
 * endpoint the MCP tool reads, so the console does not become a second source of
 * truth for the values.
 *
 * Both screens show the same row shape on purpose: the reader arrives either
 * from the notification ("which key was this?") or from the request ("what left
 * this machine?"), and the answer should not depend on the door they came in by.
 */

/** The translator `lib/i18n` hands a component (`t`). */
type Translate = (key: string, values?: Record<string, unknown>) => string;

/** The tone names the shared tag chip understands (`patterns/badges` and the legacy `common/Badges`). */
type InlineTagTone = "default" | "green" | "danger" | "gold" | "accent" | "blue" | "mask";

/**
 * The tag chip is passed in by the caller rather than imported here: the events
 * page and the trace page each already own one (the Tailwind primitive and the
 * legacy sheet), and the row must render the same chip either way.
 */
type InlineTagComponent = ComponentType<{
  children?: ReactNode;
  tone?: InlineTagTone;
  title?: string;
  className?: string;
}>;

/** One replacement row of `GET /api/secret-masks` (`credentialMaskAuditView`). */
export type CredentialMaskItem = {
  id: string;
  trace_id?: string;
  event_index?: number;
  rule?: string;
  vendor?: string;
  kind?: string;
  confidence?: string;
  score?: number;
  reasons?: string;
  start?: number;
  end?: number;
  value_length?: number;
  original?: string;
  stand_in?: string;
  value_hash?: string;
  storage_mode?: string;
  detected_at?: string;
};

/**
 * `GET /api/secret-masks` -> `credentialMaskAuditListResponse`.
 *
 * There is no zod contract for this endpoint in `lib/api/schemas.ts`, so the
 * payload is described here and the helpers in `lib/credentialMasks.js` keep
 * tolerating a missing member.
 */
export type CredentialMaskPayload = {
  items?: CredentialMaskItem[];
  page?: number;
  page_size?: number;
  total?: number;
  total_pages?: number;
  storage_mode?: string;
  refreshed_at?: string;
};

/** One group of rows that share the same original value (`groupCredentialMasks`). */
type CredentialMaskGroup = {
  key: string;
  representative: CredentialMaskItem;
  masks: CredentialMaskItem[];
  count: number;
  offsets: { start?: number; end?: number; rule?: string }[];
};

/** Locate one replacement in the recorded request; the caller owns the write. */
type LocateMask = (mask: CredentialMaskItem) => void | Promise<void>;

function ruleMeta(mask: CredentialMaskItem | null | undefined) {
  return [mask?.vendor, mask?.kind].filter(Boolean).join(" · ");
}

/*
 * The replacement row, written against the primitives instead of the legacy
 * sheet: one row per replaced value, ruled like every other list in the audit
 * tab, with the pair of values printed in full because confirming them is what
 * this row is for. The card is the panel around the list, so the rows carry the
 * dividers and the panel carries the frame and the padding.
 */
const PANEL =
  "audit-panel credential-mask-panel mb-0 block overflow-hidden rounded-xl border border-border-subtle bg-card p-0 shadow-[var(--shadow-xs)]";
const PANEL_HEAD = "panel-head mb-0 flex flex-wrap items-start justify-between gap-3 border-b border-border-subtle px-5 py-4";
const PANEL_TITLE = "m-0 text-base font-semibold leading-[1.3] tracking-[-0.01em] text-foreground";
const SECTION_HINT = "trace-subline text-xs leading-relaxed text-muted-foreground";
const TAG_ROW = "trace-tag-group flex flex-wrap items-center gap-1.5";
const ROW =
  "finding-card credential-mask-card grid gap-3 rounded-none border-x-0 border-t-0 border-b border-border-subtle bg-transparent px-4 py-3 last:border-0 hover:bg-accent/40";
const ROW_HEAD = "finding-card-head flex flex-wrap items-start justify-between gap-3.5";
const RULE_NAME = "mono block font-sans text-base font-semibold text-foreground";
const RULE_META = "block text-xs text-muted-foreground";
const PAIR = "credential-mask-pair grid gap-2.5";
const PAIR_VALUE = "credential-mask-value grid min-w-0 gap-1";
const PAIR_LABEL = "credential-mask-label text-xs text-muted-foreground";
const CODE_ROW = "credential-mask-code-row flex min-w-0 items-start gap-1.5";
const CODE =
  "credential-mask-code mono block min-w-0 flex-1 rounded-sm border border-border-subtle bg-input px-2.5 py-2 font-mono text-xs break-all";
const MISSING = "credential-mask-missing text-xs text-muted-foreground";
const LOCATE =
  "credential-mask-locate mt-1 inline-flex size-7 flex-none cursor-pointer items-center justify-center rounded-sm border border-border bg-card text-faint hover:border-brand hover:bg-secondary hover:text-brand disabled:cursor-progress disabled:opacity-60";
const FOOT = "finding-card-where-meta credential-mask-foot flex flex-wrap items-center gap-2 text-label text-faint";
const OCCURRENCES = "credential-mask-occurrences mt-1 flex flex-1 basis-full flex-wrap items-center gap-1";
const LIST = "credential-mask-list flex flex-col";
const EVENT = "credential-mask-event grid gap-2.5 border-t border-border-subtle pt-1";
const EVENT_HEAD = "credential-mask-event-head flex flex-wrap items-baseline gap-2";
const EVENT_TITLE = "m-0 font-sans text-base font-semibold text-foreground";

/**
 * One replacement: what the client sent, and what the upstream received.
 *
 * The labels name the direction rather than the table columns, because
 * "original" and "stand-in" only mean something once the reader knows which way
 * the request was going. The length is printed next to the pair so a reader can
 * see at a glance that the stand-in preserved it - the property the proxy
 * depends on, since it forwards the upstream Content-Length verbatim.
 */

type CredentialMaskRowProps = {
  mask: CredentialMaskItem;
  occurrences?: CredentialMaskItem[];
  t: Translate;
  InlineTag: InlineTagComponent;
  onLocate?: LocateMask | null;
  locating?: boolean;
};

function CredentialMaskRow({ mask, occurrences = [], t, InlineTag, onLocate, locating = false }: CredentialMaskRowProps) {
  const original = String(mask?.original || "");
  const standIn = String(mask?.stand_in || "");
  const length = Number(mask?.value_length || original.length || standIn.length || 0);
  return (
    <article className={ROW}>
      <div className={ROW_HEAD}>
        <div className="min-w-0">
          <strong className={RULE_NAME}>{mask?.rule || "-"}</strong>
          <span className={RULE_META}>{ruleMeta(mask) || "-"}</span>
        </div>
        <div className={TAG_ROW}>
          {mask?.confidence ? <InlineTag tone={mask.confidence === "high" ? "danger" : "gold"}>{mask.confidence}</InlineTag> : null}
          <InlineTag>{t("masks.offset", { start: mask?.start ?? 0, end: mask?.end ?? 0 })}</InlineTag>
          {length ? <InlineTag>{t("masks.length", { length })}</InlineTag> : null}
        </div>
      </div>
      <div className={PAIR}>
        <div className={PAIR_VALUE}>
          <span className={PAIR_LABEL}>{t("masks.original")}</span>
          <div className={CODE_ROW}>
            {original ? <code className={CODE}>{original}</code> : <span className={MISSING}>{t("masks.originalUnavailable")}</span>}
            {original && onLocate ? (
              <button
                type="button"
                className={LOCATE}
                title={t("masks.locateHint")}
                aria-label={t("masks.locateHint")}
                aria-busy={locating ? "true" : "false"}
                disabled={locating}
                onClick={() => onLocate(mask)}
              >
                <Crosshair size={13} aria-hidden="true" />
              </button>
            ) : null}
          </div>
        </div>
        <div className={PAIR_VALUE}>
          <span className={PAIR_LABEL}>{t("masks.standIn")}</span>
          {standIn ? (
            <code className={`${CODE} border-agent-mask-border bg-agent-mask-soft text-agent-mask-strong`}>{standIn}</code>
          ) : (
            <span className={MISSING}>{t("masks.standInUnavailable")}</span>
          )}
        </div>
      </div>
      <div className={FOOT}>
        {[mask?.storage_mode ? t("masks.storageMode", { mode: mask.storage_mode }) : "", mask?.detected_at ? String(mask.detected_at) : ""]
          .filter(Boolean)
          .join(" · ")}
        {occurrences.length > 1 ? (
          <div className={OCCURRENCES}>
            <span className={PAIR_LABEL}>{t("masks.occurrences", { count: occurrences.length })}</span>
            {occurrences.map((item) => (
              <InlineTag key={`${item.rule || ""}-${item.start ?? 0}-${item.end ?? 0}`}>
                {t("masks.offset", { start: item.start ?? 0, end: item.end ?? 0 })}
              </InlineTag>
            ))}
          </div>
        ) : null}
      </div>
    </article>
  );
}

/**
 * The list itself, with the three states a read can be in. It is separate from
 * the cards below so a caller that already owns a card (the events page) can
 * inline it.
 */

export type CredentialMaskListProps = {
  masks?: CredentialMaskPayload | null;
  loading?: boolean;
  /** The read's error message; `useJSON` reports "" when there is none. */
  error?: string;
  t: Translate;
  InlineTag: InlineTagComponent;
  emptyTitle?: string;
  emptyDetail?: string;
  onLocate?: LocateMask | null;
};

export function CredentialMaskList({
  masks,
  loading = false,
  error = "",
  t,
  InlineTag,
  emptyTitle = "",
  emptyDetail = "",
  onLocate = null,
}: CredentialMaskListProps) {
  const [locatingID, setLocatingID] = useState("");
  const locate = async (mask: CredentialMaskItem) => {
    if (!onLocate || locatingID) {
      return;
    }
    setLocatingID(mask.id);
    try {
      await onLocate(mask);
    } finally {
      setLocatingID("");
    }
  };
  if (error) {
    return <EmptyState title={t("masks.loadError")} detail={error} tone="danger" compact icon={undefined} className="m-4" />;
  }
  if (loading && !masks) {
    return <EmptyState title={t("masks.loading")} detail={t("masks.loadingDetail")} compact icon={undefined} className="m-4" />;
  }
  const items: CredentialMaskItem[] = sortCredentialMasks(credentialMaskItems(masks));
  const groups = groupCredentialMasks(items) as CredentialMaskGroup[];
  if (!items.length) {
    return (
      <EmptyState
        title={emptyTitle || t("masks.empty")}
        detail={emptyDetail || t("masks.emptyDetail")}
        compact
        icon={undefined}
        className="m-4"
      />
    );
  }
  return (
    <div className={LIST}>
      {groups.map((group) => (
        <CredentialMaskRow
          key={group.key}
          mask={group.representative}
          occurrences={group.masks}
          t={t}
          InlineTag={InlineTag}
          onLocate={onLocate ? locate : null}
          locating={locatingID === group.representative?.id}
        />
      ))}
    </div>
  );
}

/**
 * The audit tab's card: every credential the proxy replaced while recording this
 * trace. It sits above the findings because it is the request's own fact - the
 * bytes that left the machine - while a finding is a detector's opinion.
 */

export type CredentialMaskSectionProps = {
  traceID: string;
  t: Translate;
  InlineTag: InlineTagComponent;
  onLocate?: LocateMask | null;
};

export function CredentialMaskSection({ traceID, t, InlineTag, onLocate }: CredentialMaskSectionProps) {
  const url = credentialMaskURLForTrace(traceID);
  const masks = useJSON<CredentialMaskPayload>(url, [traceID]);
  const groups = groupCredentialMasks(credentialMaskItems(masks.data)) as CredentialMaskGroup[];
  const count = groups.reduce((total, group) => total + group.count, 0);
  return (
    <Card as="section" className={PANEL}>
      <div className={PANEL_HEAD}>
        <div className="min-w-0">
          <h2 className={PANEL_TITLE}>{t("masks.title")}</h2>
          <span className={SECTION_HINT}>{t("masks.sectionDetail")}</span>
        </div>
        <InlineTag tone={count ? "gold" : "default"}>{t(count === 1 ? "masks.countOne" : "masks.count", { count })}</InlineTag>
      </div>
      <CredentialMaskList masks={masks.data} loading={masks.loading} error={masks.error} t={t} InlineTag={InlineTag} onLocate={onLocate} />
    </Card>
  );
}

/**
 * The events page block. A notification names a rule and a trace; this resolves
 * it to the pair the audit table holds, so "a key was masked" is answerable
 * without leaving the inbox. The caller renders it only for a credential_masked
 * event, so the read stays parked for every other notification.
 */

export type CredentialMaskEventSectionProps = {
  event: SystemEvent;
  t: Translate;
  InlineTag: InlineTagComponent;
};

export function CredentialMaskEventSection({ event, t, InlineTag }: CredentialMaskEventSectionProps) {
  const url = credentialMaskURLForEvent(event);
  const masks = useJSON<CredentialMaskPayload>(url, [event?.id]);
  return (
    <section className={EVENT}>
      <div className={EVENT_HEAD}>
        <h3 className={EVENT_TITLE}>{t("masks.eventTitle")}</h3>
        <span className={SECTION_HINT}>{t("masks.eventDetail")}</span>
      </div>
      <CredentialMaskList
        masks={masks.data}
        loading={masks.loading}
        error={masks.error}
        t={t}
        InlineTag={InlineTag}
        emptyTitle={t("masks.eventEmpty")}
        emptyDetail={t("masks.eventEmptyDetail")}
      />
    </section>
  );
}
