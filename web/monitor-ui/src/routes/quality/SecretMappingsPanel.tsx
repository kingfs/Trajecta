import { ShieldOff, Trash2 } from "lucide-react";
import { type FormEvent, useEffect, useState } from "react";
import { useSearchParams } from "react-router-dom";
import { DetailMetaPill, InlineTag } from "@/components/patterns/badges";
import { useConfirm } from "@/components/patterns/confirm-dialog";
import { DataPagination as Pager } from "@/components/patterns/data-pagination";
import { EmptyState } from "@/components/patterns/empty-state";
import { PANEL } from "@/components/patterns/surface";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { useJSON } from "@/hooks/useJSON";
import { useRefresh } from "@/hooks/useRefresh";
import { apiPaths, apiURL, deleteJSON, postJSON } from "@/lib/api";
import { secretSuppressionInputSchema } from "@/lib/api/writeSchemas";
import { z } from "@/lib/api/zod";
import { useI18n } from "@/lib/i18n";
import { setOrDeleteParam } from "@/lib/monitor";
import { useWriteMutation } from "@/lib/mutations";
import { formatBytes, formatCount } from "../system/format";

const PAGE_SIZE = 25;

// The row's seq is a UI concern; the suppression payload itself is the shared
// named contract, extended only with the seq the caller needs for its spinner.
const suppressionWithSeqSchema = secretSuppressionInputSchema.extend({ seq: z.number() });

const PANEL_HEAD = "mb-0 flex flex-wrap items-start justify-between gap-3 border-b border-border-subtle px-5 py-4";
const PANEL_BODY = "flex flex-col gap-4 p-5";
const SECTION_TITLE = "text-base font-semibold text-foreground";
const TAG_ROW = "flex flex-wrap items-center gap-1.5";
const ROW = "grid items-center gap-3 border-b border-border-subtle px-4 py-3 last:border-0 hover:bg-accent/40";
const FINDING_HEAD = "flex flex-wrap items-start justify-between gap-3";
const MUTED = "text-xs leading-relaxed text-muted-foreground";
const LABEL = "text-label font-semibold uppercase tracking-[0.08em] text-faint";
const FILTER_BAR = "filter-bar mb-0 flex flex-wrap items-end gap-3";
const CODE =
  "credential-mask-code block rounded-md border border-border-subtle bg-input px-2.5 py-2 font-mono text-xs break-all text-foreground";

type MappingStore = {
  path?: string;
  file_size_bytes?: number;
  entry_count?: number;
  encrypted_rows?: number;
  plaintext_rows?: number;
  unreadable_rows?: number;
};

type SecretMapping = {
  seq: number;
  real?: string;
  fake?: string;
  real_length?: number;
  fake_length?: number;
  encrypted?: boolean;
  decode_error?: string;
};

type MappingList = {
  items: SecretMapping[] | null;
  total: number;
  total_pages?: number;
  store?: MappingStore;
  available?: boolean;
};

/**
 * The global credential-mapping table.
 *
 * The trace audit tab answers "what stood in for what in this exchange"; this
 * page answers the other question: which values does the installation already
 * recognize, and which fake did it assign them? The rows come from the same
 * bbolt file the proxy loads at startup, not from a per-trace table, so a false
 * positive can be found even after its trace was pruned.
 *
 * Deletion is live. It removes the pair from the running Vault as well as from
 * the file, and the row can come back the next time the detector matches the
 * same value - the page removes a mapping, not a rule.
 */
export function SecretMappingsPanel() {
  const { t } = useI18n();
  const confirm = useConfirm();
  const refresh = useRefresh();
  const [searchParams, setSearchParams] = useSearchParams();
  const page = Math.max(1, Number.parseInt(searchParams.get("page") || "1", 10) || 1);
  const q = searchParams.get("q") || "";
  const [query, setQuery] = useState(q);

  useEffect(() => {
    setQuery(q);
  }, [q]);

  const params = new URLSearchParams({ page: String(page), page_size: String(PAGE_SIZE) });
  if (q) {
    params.set("q", q);
  }
  const mappings = useJSON<MappingList>(apiURL(apiPaths.secretMappings, params), [page, q]);
  const data = mappings.data;
  const items = data?.items ?? [];
  const total = data?.total ?? 0;
  const totalPages = Math.max(1, data?.total_pages ?? 1);
  const store = data?.store ?? null;
  const available = data?.available !== false;

  // Deleting the last row of the last page leaves the URL pointing past the
  // served range; the server clamps the response, but the pager reads the query
  // parameter. Pull the URL back to the page that still exists.
  useEffect(() => {
    if (data && page > totalPages) {
      const next = new URLSearchParams(searchParams);
      if (totalPages <= 1) {
        next.delete("page");
      } else {
        next.set("page", String(totalPages));
      }
      setSearchParams(next, { replace: true });
    }
  }, [data, page, totalPages, searchParams, setSearchParams]);

  const removeMapping = useWriteMutation({
    mutationFn: (seq: number) => deleteJSON(apiPaths.secretMapping(seq)),
    success: (result: { seq?: number } | null) => t("quality.mappings.deleted", { seq: result?.seq ?? "-" }),
    error: "quality.mappings.deleteError",
    onSuccess: () => refresh(),
  });
  const suppressMapping = useWriteMutation({
    mutationFn: ({ seq: _seq, ...payload }: { seq: number; rule: string; real: string; reason: string }) =>
      postJSON(apiPaths.secretSuppressions, payload),
    inputSchema: suppressionWithSeqSchema,
    success: "quality.mappings.suppressed",
    error: "quality.mappings.suppressError",
    onSuccess: () => refresh(),
  });
  const busySeq = removeMapping.isPending ? removeMapping.variables : null;
  const suppressingSeq = suppressMapping.isPending ? suppressMapping.variables?.seq : null;
  const rowBusy = (seq: number) => busySeq === seq || suppressingSeq === seq;

  const applySearch = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    const next = new URLSearchParams(searchParams);
    setOrDeleteParam(next, "q", query.trim());
    next.delete("page");
    setSearchParams(next);
  };
  const resetSearch = () => {
    setQuery("");
    const next = new URLSearchParams(searchParams);
    next.delete("q");
    next.delete("page");
    setSearchParams(next);
  };
  const setPage = (nextPage: number) => {
    const next = new URLSearchParams(searchParams);
    if (nextPage <= 1) {
      next.delete("page");
    } else {
      next.set("page", String(nextPage));
    }
    setSearchParams(next);
  };
  const confirmDelete = async (item: SecretMapping) => {
    if (!(await confirm({ title: t("quality.mappings.deleteConfirm", { seq: item.seq }), tone: "danger" }))) return;
    removeMapping.mutate(item.seq);
  };
  const confirmSuppress = async (item: SecretMapping) => {
    if (!(await confirm({ title: t("quality.mappings.suppressConfirm") }))) return;
    if (!item.real) return;
    suppressMapping.mutate({ seq: item.seq, rule: "", real: item.real, reason: t("quality.mappings.suppressReason") });
  };

  if (mappings.error) {
    return <EmptyState title={t("quality.mappings.loadError")} detail={mappings.error} tone="danger" />;
  }
  if (mappings.loading && !data) {
    return <EmptyState title={t("quality.mappings.loading")} detail={t("quality.mappings.loadingDetail")} />;
  }
  if (data && !available) {
    return (
      <Card as="section" className={PANEL}>
        <div className={`${PANEL_HEAD} panel-head`}>
          <div className="min-w-0">
            <h2 className={SECTION_TITLE}>{t("quality.mappings.title")}</h2>
            <span className={`block ${MUTED} trace-subline`}>{t("quality.mappings.subtitle")}</span>
          </div>
        </div>
        <div className={PANEL_BODY}>
          <EmptyState title={t("quality.mappings.unavailable")} detail={t("quality.mappings.unavailableDetail")} tone="default" />
        </div>
      </Card>
    );
  }

  return (
    <Card as="section" className={PANEL}>
      <div className={`${PANEL_HEAD} panel-head`}>
        <div className="min-w-0">
          <h2 className={SECTION_TITLE}>{t("quality.mappings.title")}</h2>
          <span className={`block ${MUTED} trace-subline`}>{t("quality.mappings.subtitle")}</span>
        </div>
        <div className={`${TAG_ROW} panel-head-actions`}>
          <InlineTag tone={total ? "gold" : "default"}>
            {q ? t("quality.mappings.matchCount", { count: total }) : t("quality.mappings.count", { count: total })}
          </InlineTag>
          <Button variant="ghost" type="button" onClick={() => refresh()}>
            {t("common.refresh")}
          </Button>
          <Pager page={page} totalPages={totalPages} onChange={setPage} />
        </div>
      </div>
      <div className={PANEL_BODY}>
        <p className={`${MUTED} system-note`}>{t("quality.mappings.hint")}</p>

        {store ? (
          <div className={`${TAG_ROW} detail-meta-strip`}>
            <DetailMetaPill label={t("quality.mappings.storePath")} value={store.path || "-"} mono />
            <DetailMetaPill label={t("quality.mappings.fileSize")} value={formatBytes(store.file_size_bytes)} />
            <DetailMetaPill label={t("quality.mappings.entries")} value={formatCount(store.entry_count)} />
            <DetailMetaPill label={t("quality.mappings.encryptedRows")} value={formatCount(store.encrypted_rows)} />
            <DetailMetaPill label={t("quality.mappings.plaintextRows")} value={formatCount(store.plaintext_rows)} />
            {store.unreadable_rows ? (
              <DetailMetaPill label={t("quality.mappings.unreadableRows")} value={formatCount(store.unreadable_rows)} />
            ) : null}
          </div>
        ) : null}

        <form className={FILTER_BAR} onSubmit={applySearch}>
          <Input
            className="min-w-[220px]"
            type="search"
            placeholder={t("quality.mappings.searchPlaceholder")}
            value={query}
            onChange={(event) => setQuery(event.target.value)}
          />
          <Button variant="ghost" type="submit">
            {t("quality.mappings.search")}
          </Button>
          <Button variant="ghost" type="button" onClick={resetSearch}>
            {t("common.reset")}
          </Button>
        </form>

        {items.length ? (
          <div className="credential-mask-list grid">
            {items.map((item) => (
              <article className={`${ROW} finding-card secret-mapping-card`} key={item.seq}>
                <div className={`${FINDING_HEAD} finding-card-head`}>
                  <div className="min-w-0">
                    <strong className="mono block font-mono text-sm font-semibold text-foreground">#{item.seq}</strong>
                    <span className={`block ${MUTED}`}>
                      {t("quality.mappings.length", {
                        real: item.real_length ?? 0,
                        fake: item.fake_length ?? 0,
                      })}
                    </span>
                  </div>
                  <div className={`${TAG_ROW} trace-tag-group`}>
                    {item.encrypted ? (
                      <InlineTag tone="green">{t("quality.mappings.encrypted")}</InlineTag>
                    ) : (
                      <InlineTag tone="gold">{t("quality.mappings.plaintext")}</InlineTag>
                    )}
                    {item.decode_error ? <InlineTag tone="danger">{t("quality.mappings.unreadableTag")}</InlineTag> : null}
                    {!item.decode_error ? (
                      <Button
                        variant="ghost"
                        size="sm"
                        disabled={rowBusy(item.seq)}
                        onClick={() => {
                          void confirmSuppress(item);
                        }}
                      >
                        <ShieldOff size={13} aria-hidden="true" />
                        <span>{t("quality.mappings.suppress")}</span>
                      </Button>
                    ) : null}
                    <Button
                      variant="danger"
                      size="sm"
                      disabled={rowBusy(item.seq)}
                      onClick={() => {
                        void confirmDelete(item);
                      }}
                    >
                      <Trash2 size={13} aria-hidden="true" />
                      <span>{t("quality.mappings.delete")}</span>
                    </Button>
                  </div>
                </div>
                {item.decode_error ? (
                  <p className={`${MUTED} credential-mask-missing`}>{t("quality.mappings.unreadableDetail")}</p>
                ) : (
                  <div className="credential-mask-pair grid gap-2.5">
                    <div className="credential-mask-value grid gap-1 min-w-0">
                      <span className={`${LABEL} credential-mask-label`}>{t("quality.mappings.real")}</span>
                      <code className={CODE}>{item.real}</code>
                    </div>
                    <div className="credential-mask-value grid gap-1 min-w-0">
                      <span className={`${LABEL} credential-mask-label`}>{t("quality.mappings.fake")}</span>
                      <code className={CODE}>{item.fake}</code>
                    </div>
                  </div>
                )}
              </article>
            ))}
          </div>
        ) : (
          <EmptyState
            title={q ? t("quality.mappings.emptySearch") : t("quality.mappings.empty")}
            detail={t("quality.mappings.emptyDetail")}
            action={
              q ? (
                <Button variant="ghost" type="button" onClick={resetSearch}>
                  {t("common.reset")}
                </Button>
              ) : null
            }
          />
        )}
      </div>
    </Card>
  );
}
