import React, { useState } from "react";
import { Crosshair } from "lucide-react";
import { Badge } from "../ui/badge";
import { Button } from "../ui/button";
import { Surface } from "../ui/surface";
import { EmptyState } from "../common/EmptyState";
import { useJSON } from "../../hooks/useJSON";
import {
  credentialMaskItems,
  credentialMaskURLForEvent,
  credentialMaskURLForTrace,
  groupCredentialMasks,
  sortCredentialMasks,
} from "../../lib/credentialMasks";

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
 *
 * The public props are unchanged: the events page renders the event block, and
 * the trace page renders the section, so neither had to move while the layout
 * around them did.
 */

function ruleMeta(mask) {
  return [mask?.vendor, mask?.kind].filter(Boolean).join(" · ");
}

/**
 * One replacement: what the client sent, and what the upstream received.
 *
 * The labels name the direction rather than the table columns, because
 * "original" and "stand-in" only mean something once the reader knows which way
 * the request was going. The length is printed next to the pair so a reader can
 * see at a glance that the stand-in preserved it - the property the proxy
 * depends on, since it forwards the upstream Content-Length verbatim.
 */
function CredentialMaskRow({ mask, occurrences = [], t, InlineTag, onLocate, locating = false }) {
  const original = String(mask?.original || "");
  const standIn = String(mask?.stand_in || "");
  const length = Number(mask?.value_length || original.length || standIn.length || 0);
  return (
    <article className="flex min-w-0 flex-col gap-2 rounded-md border border-border-subtle bg-card p-3">
      <div className="flex min-w-0 flex-wrap items-start justify-between gap-2">
        <div className="flex min-w-0 flex-col gap-0.5">
          <strong className="truncate font-mono text-xs font-semibold text-foreground">{mask?.rule || "-"}</strong>
          <span className="truncate text-label text-muted-foreground">{ruleMeta(mask) || "-"}</span>
        </div>
        <div className="flex flex-wrap items-center gap-1.5">
          {mask?.confidence ? (
            <InlineTag tone={mask.confidence === "high" ? "danger" : "gold"}>{mask.confidence}</InlineTag>
          ) : null}
          <InlineTag>{t("masks.offset", { start: mask?.start ?? 0, end: mask?.end ?? 0 })}</InlineTag>
          {length ? <InlineTag>{t("masks.length", { length })}</InlineTag> : null}
        </div>
      </div>
      <div className="grid min-w-0 gap-2 md:grid-cols-2">
        <div className="flex min-w-0 flex-col gap-1">
          <span className="text-label font-semibold tracking-[0.08em] text-faint uppercase">{t("masks.original")}</span>
          <div className="flex min-w-0 items-center gap-1.5">
            {original ? (
              <code className="min-w-0 overflow-x-auto rounded-sm bg-[var(--surface-inset)] px-1.5 py-0.5 font-mono text-xs text-foreground">
                {original}
              </code>
            ) : (
              <span className="text-xs text-faint">{t("masks.originalUnavailable")}</span>
            )}
            {original && onLocate ? (
              <Button
                variant="ghost"
                size="icon-sm"
                title={t("masks.locateHint")}
                aria-label={t("masks.locateHint")}
                aria-busy={locating ? "true" : "false"}
                disabled={locating}
                onClick={() => onLocate(mask)}
              >
                <Crosshair size={13} aria-hidden="true" />
              </Button>
            ) : null}
          </div>
        </div>
        <div className="flex min-w-0 flex-col gap-1">
          <span className="text-label font-semibold tracking-[0.08em] text-faint uppercase">{t("masks.standIn")}</span>
          {standIn ? (
            <code className="min-w-0 overflow-x-auto rounded-sm bg-[var(--surface-inset)] px-1.5 py-0.5 font-mono text-xs text-foreground">
              {standIn}
            </code>
          ) : (
            <span className="text-xs text-faint">{t("masks.standInUnavailable")}</span>
          )}
        </div>
      </div>
      <div className="flex min-w-0 flex-wrap items-center gap-2 text-label text-faint">
        {[mask?.storage_mode ? t("masks.storageMode", { mode: mask.storage_mode }) : "", mask?.detected_at ? String(mask.detected_at) : ""]
          .filter(Boolean)
          .join(" · ")}
        {occurrences.length > 1 ? (
          <div className="flex min-w-0 flex-wrap items-center gap-1.5">
            <span className="text-label font-semibold tracking-[0.08em] text-faint uppercase">
              {t("masks.occurrences", { count: occurrences.length })}
            </span>
            {occurrences.map((item) => (
              <Badge key={`${item.rule || ""}-${item.start ?? 0}-${item.end ?? 0}`}>
                {t("masks.offset", { start: item.start ?? 0, end: item.end ?? 0 })}
              </Badge>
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
export function CredentialMaskList({ masks, loading = false, error = "", t, InlineTag, emptyTitle = "", emptyDetail = "", onLocate = null }) {
  const [locatingID, setLocatingID] = useState("");
  const locate = async (mask) => {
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
    return <EmptyState title={t("masks.loadError")} detail={error} tone="danger" compact />;
  }
  if (loading && !masks) {
    return <EmptyState title={t("masks.loading")} detail={t("masks.loadingDetail")} compact />;
  }
  const items = sortCredentialMasks(credentialMaskItems(masks));
  const groups = groupCredentialMasks(items);
  if (!items.length) {
    return <EmptyState title={emptyTitle || t("masks.empty")} detail={emptyDetail || t("masks.emptyDetail")} compact />;
  }
  return (
    <div className="flex min-w-0 flex-col gap-2">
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
export function CredentialMaskSection({ traceID, t, InlineTag, onLocate }) {
  const url = credentialMaskURLForTrace(traceID);
  const masks = useJSON(url, [traceID]);
  const groups = groupCredentialMasks(credentialMaskItems(masks.data));
  const count = groups.reduce((total, group) => total + group.count, 0);
  return (
    <Surface as="section" className="flex min-w-0 flex-col">
      <header className="flex shrink-0 flex-wrap items-start justify-between gap-3 border-b border-border-subtle px-4 py-2.5">
        <div className="flex min-w-0 flex-col gap-0.5">
          <h2 className="text-sm font-semibold text-foreground">{t("masks.title")}</h2>
          <span className="text-label leading-relaxed text-faint">{t("masks.sectionDetail")}</span>
        </div>
        <InlineTag tone={count ? "gold" : "default"}>{t(count === 1 ? "masks.countOne" : "masks.count", { count })}</InlineTag>
      </header>
      <div className="flex min-w-0 flex-col gap-3 p-4">
        <CredentialMaskList masks={masks.data} loading={masks.loading} error={masks.error} t={t} InlineTag={InlineTag} onLocate={onLocate} />
      </div>
    </Surface>
  );
}

/**
 * The events page block. A notification names a rule and a trace; this resolves
 * it to the pair the audit table holds, so "a key was masked" is answerable
 * without leaving the inbox. The caller renders it only for a credential_masked
 * event, so the read stays parked for every other notification.
 */
export function CredentialMaskEventSection({ event, t, InlineTag }) {
  const url = credentialMaskURLForEvent(event);
  const masks = useJSON(url, [event?.id]);
  return (
    <section className="flex min-w-0 flex-col gap-2 border-t border-border-subtle pt-3">
      <div className="flex min-w-0 flex-col gap-0.5">
        <h3 className="text-xs font-semibold text-foreground">{t("masks.eventTitle")}</h3>
        <span className="text-label leading-relaxed text-faint">{t("masks.eventDetail")}</span>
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
