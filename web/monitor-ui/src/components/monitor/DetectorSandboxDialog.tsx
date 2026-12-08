import { type FormEvent, useState } from "react";
import { apiPaths, postJSON } from "../../lib/api";
import { sandboxFindingRows, sandboxStandInState } from "../../lib/detectorStats";
import { useI18n } from "../../lib/i18n";
import { useWriteMutation } from "../../lib/mutations";
import { InlineTag } from "../patterns/badges";
import { EmptyState } from "../patterns/empty-state";
import { Button } from "../ui/button";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "../ui/dialog";
import { Textarea } from "../ui/textarea";

/**
 * The read-only secretmask rule sandbox: paste a body, run the builtin scanner
 * over it (POST /api/detector-plugins/secretmask/test) and read every finding's
 * rule, span, confidence, suppression decision and format-preserving stand-in.
 *
 * The server renders stand-ins with a throwaway in-memory vault, so a run never
 * writes the durable mapping store, the suppression list or an audit row. The
 * dialog says so explicitly: an operator pasting a real credential here must
 * know the pair will not be remembered (or restored) anywhere.
 */

/** The POST body of `POST /api/detector-plugins/secretmask/test` (`detectorTestRequest`). */
export type DetectorSandboxRequest = {
  body: string;
};

/** One finding of the sandbox response (`detectorTestFinding`) before normalization. */
export type DetectorSandboxFinding = {
  rule: string;
  vendor?: string;
  kind?: string;
  start: number;
  end: number;
  score: number;
  confidence: string;
  reasons: string;
  maskable: boolean;
  suppressed: boolean;
  stand_in?: string;
};

/** `POST /api/detector-plugins/secretmask/test` -> `detectorTestResponse`. */
export type DetectorSandboxResult = {
  body_length: number;
  findings: DetectorSandboxFinding[];
};

/** One row of `sandboxFindingRows` (lib/detectorStats.js), already normalized. */
type SandboxFindingRow = {
  rule: string;
  vendor: string;
  kind: string;
  start: number;
  end: number;
  score: number;
  confidence: string;
  reasons: string;
  maskable: boolean;
  suppressed: boolean;
  standIn: string;
};

export type DetectorSandboxDialogProps = {
  open: boolean;
  onOpenChange: (open: boolean) => void;
};

/*
 * The sandbox reuses the detection stats table chrome so the rule tally and a
 * pasted body's findings read the same way. A stand-in can be as long as the
 * value it replaces, so the last column wraps instead of widening the dialog.
 */
const TH = "border-b border-border-subtle px-2.5 py-1.5 text-left font-medium whitespace-nowrap text-muted-foreground";
const TD = "border-b border-border-subtle px-2.5 py-1.5 align-top";

export function DetectorSandboxDialog({ open, onOpenChange }: DetectorSandboxDialogProps) {
  const { t } = useI18n();
  const [body, setBody] = useState("");
  const [result, setResult] = useState<DetectorSandboxResult | null>(null);

  const run = useWriteMutation({
    mutationFn: (payload: DetectorSandboxRequest) => postJSON(apiPaths.detectorPluginSecretmaskTest, payload),
    error: "plugins.sandbox.error",
    onSuccess: (data: DetectorSandboxResult) => setResult(data),
    onError: () => setResult(null),
  });

  const submit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (!body.trim() || run.isPending) return;
    setResult(null);
    run.mutate({ body });
  };

  const rows: SandboxFindingRow[] = sandboxFindingRows(result);

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent
        className="detector-sandbox-modal grid w-[min(760px,calc(100vw_-_32px))] max-h-[86vh] gap-3 overflow-y-auto rounded-xl border border-border bg-card p-5 shadow-[var(--shadow-lg)]"
        showClose
      >
        <DialogHeader>
          <div>
            <p className="eyebrow m-0 mb-1 text-[11px] font-semibold tracking-[0.08em] uppercase text-faint">
              {t("plugins.sandbox.eyebrow")}
            </p>
            <DialogTitle>{t("plugins.sandbox.title")}</DialogTitle>
            <DialogDescription>{t("plugins.sandbox.readOnly")}</DialogDescription>
          </div>
        </DialogHeader>
        <form className="detector-sandbox-form grid gap-2.5" onSubmit={submit}>
          <Textarea
            className="detector-sandbox-input mono min-h-[150px] resize-y bg-input p-2.5 font-mono text-xs"
            rows={8}
            value={body}
            onChange={(event) => setBody(event.target.value)}
            placeholder={t("plugins.sandbox.bodyPlaceholder")}
            aria-label={t("plugins.sandbox.bodyLabel")}
            spellCheck={false}
          />
          <DialogFooter className="mt-0 flex flex-wrap justify-end gap-2">
            <Button variant="ghost" type="button" onClick={() => onOpenChange(false)}>
              {t("common.close")}
            </Button>
            <Button variant="primary" type="submit" disabled={run.isPending || !body.trim()}>
              {run.isPending ? t("plugins.sandbox.running") : t("plugins.sandbox.run")}
            </Button>
          </DialogFooter>
        </form>

        {run.isError ? (
          <EmptyState
            title={t("plugins.sandbox.failed")}
            detail={run.error?.message || t("plugins.sandbox.error")}
            tone="danger"
            compact
            icon={undefined}
          />
        ) : null}

        {result && !run.isError ? (
          rows.length ? (
            <>
              <p className="system-note m-0 text-xs leading-relaxed text-muted-foreground">
                {t("plugins.sandbox.findings", { count: rows.length, length: result.body_length ?? 0 })}
              </p>
              <div className="detector-stats-table-wrap overflow-x-auto">
                <table className="detector-stats-table detector-sandbox-table w-full border-collapse font-sans text-xs">
                  <thead>
                    <tr>
                      <th className={TH}>{t("plugins.sandbox.colRule")}</th>
                      <th className={TH}>{t("plugins.sandbox.colSpan")}</th>
                      <th className={TH}>{t("plugins.sandbox.colConfidence")}</th>
                      <th className={TH}>{t("plugins.sandbox.colState")}</th>
                      <th className={TH}>{t("plugins.sandbox.colStandIn")}</th>
                    </tr>
                  </thead>
                  <tbody>
                    {rows.map((row, index) => (
                      <tr
                        // biome-ignore lint/suspicious/noArrayIndexKey: two findings can share a rule and the same span, so the position keeps the keys unique
                        key={`${row.rule}:${row.start}:${row.end}:${index}`}
                      >
                        <td className={`${TD} mono font-mono`}>
                          {row.rule}
                          {row.vendor ? <span className="detector-rule-vendor text-[11px] text-faint"> {row.vendor}</span> : null}
                        </td>
                        <td className={`${TD} mono font-mono`}>
                          {row.start}–{row.end}
                        </td>
                        <td className={TD} title={row.reasons || undefined}>
                          {row.confidence || "—"}
                          <span className="detector-rule-vendor text-[11px] text-faint"> ({row.score})</span>
                        </td>
                        <td className={TD}>
                          {row.suppressed ? (
                            <InlineTag tone="gold" title={undefined}>
                              {t("plugins.sandbox.suppressed")}
                            </InlineTag>
                          ) : row.maskable ? (
                            <InlineTag tone="green" title={undefined}>
                              {t("plugins.sandbox.masked")}
                            </InlineTag>
                          ) : (
                            <InlineTag title={undefined}>{t("plugins.detectionReportOnly")}</InlineTag>
                          )}
                        </td>
                        <td className={TD}>
                          <SandboxStandIn finding={row} />
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            </>
          ) : (
            <EmptyState
              title={t("plugins.sandbox.noHits")}
              detail={t("plugins.sandbox.noHitsDetail", { length: result.body_length ?? 0 })}
              compact
              icon={undefined}
            />
          )
        ) : null}
      </DialogContent>
    </Dialog>
  );
}

function SandboxStandIn({ finding }: { finding: SandboxFindingRow }) {
  const { t } = useI18n();
  const state = sandboxStandInState(finding);
  if (state === "stand_in") {
    return (
      <code className="credential-mask-code detector-sandbox-standin mono block rounded-sm border border-border-subtle bg-input px-1.5 py-0.5 font-mono text-xs wrap-anywhere">
        {finding.standIn}
      </code>
    );
  }
  if (state === "suppressed") {
    return <span className="trace-subline text-xs leading-relaxed text-muted-foreground">{t("plugins.sandbox.suppressedHint")}</span>;
  }
  if (state === "report_only") {
    return <span className="trace-subline text-xs leading-relaxed text-muted-foreground">{t("plugins.sandbox.reportOnlyHint")}</span>;
  }
  return <span className="trace-subline text-xs leading-relaxed text-muted-foreground">—</span>;
}
