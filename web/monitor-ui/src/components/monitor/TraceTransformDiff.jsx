import React, { useMemo } from "react";
import { ArrowRight, ChevronRight } from "lucide-react";
import { Panel } from "../ui/surface";
import { Badge } from "../ui/badge";
import { Tooltip } from "../ui/tooltip";
import { EmptyState } from "../common/EmptyState";
import { useI18n } from "../../lib/i18n";
import {
  buildMaskPairRows,
  buildTransformLedger,
  formatByteCount,
  formatByteDelta,
  shortDigest,
} from "../../lib/traceViz";

/*
 * The 变换账本: what actually left this machine.
 *
 * It is deliberately a ledger, not a side-by-side diff. The cassette keeps the
 * client exchange verbatim and never stores the upstream body (a hard format
 * invariant), so a diff view has one real column and one invented one. What the
 * forwarding path *did* is recorded additively in `transform`: alias, protocol,
 * masking rules with a count, injected fields, the two byte counts and a digest
 * of the wire bytes. That is what this component shows, and it labels each row
 * as evidence rather than trying to reconstruct bytes it does not have.
 *
 * A trace with a recorded ledger and no entries states the fact "sent as-is"; a
 * trace from before the ledger existed states that it is unknown. Never a
 * fallback dressed up as a fact.
 *
 * Masked originals are never rendered here. The audit rows carry them, and this
 * view only groups by rule + stand-in + length, so the original has no route
 * into the DOM and none into a shareable URL (the pair list is a native
 * disclosure with no URL state).
 */

const ENTRY_META = {
  alias: { label: "traceviz.transform.entry.alias", why: "traceviz.transform.why.alias" },
  protocol: { label: "traceviz.transform.entry.protocol", why: "traceviz.transform.why.protocol" },
  mask: { label: "traceviz.transform.entry.mask", why: "traceviz.transform.why.mask" },
  streamOptions: { label: "traceviz.transform.entry.streamOptions", why: "traceviz.transform.why.streamOptions" },
};

const CONFIDENCE_KEY = {
  high: "traceviz.transform.confidenceHigh",
  medium: "traceviz.transform.confidenceMedium",
  low: "traceviz.transform.confidenceLow",
};

function readByteLength(value) {
  const number = Number(value);
  return Number.isFinite(number) && number >= 0 ? number : null;
}

function EntryValue({ entry, t }) {
  if (entry.id === "mask") {
    return (
      <div className="flex flex-wrap items-center gap-1.5">
        <Badge>{t("traceviz.transform.count", { count: entry.count })}</Badge>
        {entry.rules.length ? (
          <>
            <span className="text-xs text-faint">{t("traceviz.transform.rules")}</span>
            {entry.rules.map((rule) => (
              <Badge key={rule} tone="violet">
                <span className="font-mono">{rule}</span>
              </Badge>
            ))}
          </>
        ) : (
          <span className="text-xs text-faint">{t("traceviz.transform.rulesMissing")}</span>
        )}
      </div>
    );
  }
  if (entry.id === "streamOptions") {
    return <span className="font-mono text-sm text-foreground">{entry.field}</span>;
  }
  return (
    <span className="flex min-w-0 flex-wrap items-center gap-1.5 font-mono text-sm text-foreground">
      <span className="break-all">{entry.from}</span>
      <ArrowRight aria-hidden="true" className="size-3 shrink-0 text-faint" />
      <span className="break-all">{entry.to}</span>
    </span>
  );
}

export function TraceTransformDiff({ header = null, raw = null, maskPairs = null, className = "" }) {
  const { t } = useI18n();
  // Both props are accepted in their unwrapped form (prelude meta, `/raw`
  // payload) and in the whole-object form a fetch hook may hand over.
  const rawPayload = raw?.data ?? raw;
  const meta = (header?.meta ?? header) || rawPayload?.header?.meta || null;
  const ledger = useMemo(() => buildTransformLedger(meta), [meta]);
  const pairs = useMemo(() => buildMaskPairRows(maskPairs), [maskPairs]);
  const recordedBodyBytes = readByteLength(rawPayload?.header?.layout?.req_body_len);
  const unit = t("traceviz.unit.byte");
  const delta = ledger.bytes ? formatByteDelta(ledger.bytes.client, ledger.bytes.wire, unit) : null;
  const maskEntry = ledger.entries.find((entry) => entry.id === "mask") ?? null;

  if (!meta && !rawPayload) {
    return (
      <Panel className={className} header={t("traceviz.transform.title")}>
        <EmptyState
          title={t("traceviz.transform.empty")}
          detail={t("traceviz.transform.emptyDetail")}
          compact
        />
      </Panel>
    );
  }

  return (
    <Panel className={className} header={t("traceviz.transform.title")}>
      <div className="flex min-w-0 flex-col gap-4">
        {ledger.state === "clean" ? (
          <div className="flex flex-col gap-1">
            <p className="text-sm font-medium text-foreground">{t("traceviz.transform.nothingChanged")}</p>
            <p className="text-xs text-muted-foreground">{t("traceviz.transform.nothingChangedDetail")}</p>
          </div>
        ) : null}
        {ledger.state === "unrecorded" ? (
          <div className="flex flex-col gap-1">
            <p className="text-sm font-medium text-warning-strong">{t("traceviz.transform.unrecorded")}</p>
            <p className="text-xs text-muted-foreground">{t("traceviz.transform.unrecordedDetail")}</p>
          </div>
        ) : null}
        {ledger.state === "partial" ? (
          <div className="flex flex-col gap-1">
            <p className="text-sm font-medium text-warning-strong">{t("traceviz.transform.partial")}</p>
            <p className="text-xs text-muted-foreground">{t("traceviz.transform.partialDetail")}</p>
          </div>
        ) : null}

        {ledger.entries.length ? (
          <ul className="flex flex-col divide-y divide-border-subtle">
            {ledger.entries.map((entry) => {
              const label = ENTRY_META[entry.id];
              if (!label) {
                return null;
              }
              return (
                <li key={entry.id} className="flex flex-col gap-1.5 py-3 first:pt-0 last:pb-0">
                  <div className="flex min-w-0 flex-wrap items-baseline gap-x-2 gap-y-1">
                    <span className="text-label font-semibold tracking-[0.08em] text-faint uppercase">
                      {t(label.label)}
                    </span>
                    <EntryValue entry={entry} t={t} />
                  </div>
                  <p className="text-xs text-muted-foreground">{t(label.why)}</p>
                </li>
              );
            })}
          </ul>
        ) : null}

        {ledger.bytes ? (
          <div className="flex flex-col gap-1.5 border-t border-border-subtle pt-3">
            <span className="text-label font-semibold tracking-[0.08em] text-faint uppercase">
              {t("traceviz.transform.bytesLabel")}
            </span>
            <div className="flex flex-wrap items-center gap-2 font-mono text-sm text-foreground">
              <span className="tabular-nums">{formatByteCount(ledger.bytes.client, unit)}</span>
              <ArrowRight aria-hidden="true" className="size-3 text-faint" />
              <span className="tabular-nums">{formatByteCount(ledger.bytes.wire, unit)}</span>
              <Badge>
                <span className="tabular-nums">{delta?.text}</span>
              </Badge>
            </div>
            <p className="text-xs text-muted-foreground">{t("traceviz.transform.why.bytes")}</p>
          </div>
        ) : null}

        <div className="flex flex-col gap-1.5 border-t border-border-subtle pt-3">
          <span className="text-label font-semibold tracking-[0.08em] text-faint uppercase">
            {t("traceviz.transform.digestLabel")}
          </span>
          {ledger.digest ? (
            <Tooltip content={ledger.digest}>
              <span
                tabIndex={0}
                className="w-fit cursor-help rounded-sm font-mono text-sm break-all text-foreground outline-none focus-visible:ring-2 focus-visible:ring-ring"
              >
                {shortDigest(ledger.digest)}
              </span>
            </Tooltip>
          ) : (
            <span className="text-xs text-faint">{t("traceviz.transform.digestMissing")}</span>
          )}
        </div>

        {pairs.length || maskEntry ? (
          <div className="border-t border-border-subtle pt-3">
            {pairs.length ? (
              <details className="group">
                <summary className="flex w-fit cursor-pointer list-none items-center gap-1.5 rounded-sm text-xs text-muted-foreground outline-none focus-visible:ring-2 focus-visible:ring-ring [&::-webkit-details-marker]:hidden">
                  <ChevronRight
                    aria-hidden="true"
                    className="size-3 transition-transform group-open:rotate-90"
                  />
                  {t("traceviz.transform.pairsToggle", { count: pairs.length })}
                </summary>
                <div className="mt-2 flex flex-col gap-2">
                  <p className="text-xs text-faint">{t("traceviz.transform.pairsHint")}</p>
                  <ul className="grid gap-2">
                    {pairs.map((pair) => (
                      <li
                        key={pair.key}
                        className="rounded-md border border-border-subtle bg-secondary px-2.5 py-2"
                      >
                        <div className="flex flex-wrap items-center gap-1.5">
                          <span className="font-mono text-xs text-foreground">{pair.rule || "-"}</span>
                          <Badge>{t("traceviz.transform.length", { length: pair.length })}</Badge>
                          {CONFIDENCE_KEY[pair.confidence] ? (
                            <Badge tone={pair.confidence === "high" ? "danger" : "warning"}>
                              {t(CONFIDENCE_KEY[pair.confidence])}
                            </Badge>
                          ) : null}
                        </div>
                        <div className="mt-1.5 flex flex-wrap items-baseline gap-2">
                          <span className="text-label font-semibold tracking-[0.08em] text-faint uppercase">
                            {t("traceviz.transform.standIn")}
                          </span>
                          <code className="font-mono text-xs break-all text-foreground">
                            {pair.standIn || "-"}
                          </code>
                        </div>
                        {pair.offsets.length ? (
                          <div className="mt-1.5 flex flex-wrap gap-1.5">
                            {pair.offsets.map((offset) => (
                              <Badge key={`${offset.start}-${offset.end}`}>
                                <span className="font-mono tabular-nums">
                                  {t("traceviz.transform.offset", offset)}
                                </span>
                              </Badge>
                            ))}
                          </div>
                        ) : null}
                      </li>
                    ))}
                  </ul>
                  <p className="text-xs text-faint">{t("traceviz.transform.originalWithheld")}</p>
                </div>
              </details>
            ) : (
              <p className="text-xs text-faint">{t("traceviz.transform.pairsUnavailable")}</p>
            )}
          </div>
        ) : null}

        {recordedBodyBytes === null ? null : (
          <p className="text-xs text-muted-foreground">
            {t("traceviz.transform.recordedBody", { bytes: formatByteCount(recordedBodyBytes, unit) })}
          </p>
        )}
        <p className="text-xs text-faint">{t("traceviz.transform.cassetteNote")}</p>
      </div>
    </Panel>
  );
}
