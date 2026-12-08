import React, { useEffect, useState } from "react";
import { Trash2 } from "lucide-react";
import { useSearchParams } from "react-router-dom";
import { Badge } from "../../components/ui/badge";
import { Button } from "../../components/ui/button";
import { Input, Label } from "../../components/ui/input";
import { Panel } from "../../components/ui/surface";
import { ErrorRegion, LoadingRegion } from "../../components/ui/states";
import { EmptyState } from "../../components/common/EmptyState";
import { Pager } from "../../components/common/Pager";
import { useJSON } from "../../hooks/useJSON";
import { useRefresh } from "../../hooks/useRefresh";
import { apiPaths, apiURL, deleteJSON, postJSON } from "../../lib/api";
import { useI18n } from "../../lib/i18n";
import { useWriteMutation } from "../../lib/mutations";
import { formatDateTime, setOrDeleteParam } from "../../lib/monitor";

const PAGE_SIZE = 25;

/**
 * The false-positive list.
 *
 * A mapping delete cleans up the recorded real-to-stand-in pair; it does not
 * stop the detector from matching the value again. This page is the other
 * decision: while an entry exists, the Vault skips the matching rule/value
 * before rendering a stand-in, so no mapping, mask event or audit row is
 * produced. The rule and the note are kept so the detector can be tuned against
 * what was suppressed later.
 */
export function SecretSuppressionsPanel() {
  const { t } = useI18n();
  const refresh = useRefresh();
  const [searchParams, setSearchParams] = useSearchParams();
  const page = Math.max(1, Number.parseInt(searchParams.get("page") || "1", 10) || 1);
  const q = searchParams.get("q") || "";

  const [query, setQuery] = useState(q);
  const [rule, setRule] = useState("");
  const [real, setReal] = useState("");
  const [reason, setReason] = useState("");

  useEffect(() => {
    setQuery(q);
  }, [q]);

  const params = new URLSearchParams({ page: String(page), page_size: String(PAGE_SIZE) });
  if (q) {
    params.set("q", q);
  }
  const suppressions = useJSON(apiURL(apiPaths.secretSuppressions, params), [page, q]);
  const data = suppressions.data;
  const items = data?.items || [];
  const total = data?.total ?? 0;
  const totalPages = Math.max(1, data?.total_pages ?? 1);
  const rules = data?.rules || [];
  const available = data?.available !== false;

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

  const add = useWriteMutation({
    mutationFn: (payload) => postJSON(apiPaths.secretSuppressions, payload),
    success: "quality.suppressions.added",
    error: "quality.suppressions.addError",
    onSuccess: () => {
      setRule("");
      setReal("");
      setReason("");
      refresh();
    },
  });

  const remove = useWriteMutation({
    mutationFn: (id) => deleteJSON(apiPaths.secretSuppression(id)),
    success: "quality.suppressions.deleted",
    error: "quality.suppressions.deleteError",
    onSuccess: () => refresh(),
  });
  const busyID = remove.isPending ? remove.variables : null;

  const submit = (event) => {
    event.preventDefault();
    if (!real) {
      return;
    }
    add.mutate({ rule: rule.trim(), real, reason: reason.trim() });
  };
  const applySearch = (event) => {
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
  const setPage = (nextPage) => {
    const next = new URLSearchParams(searchParams);
    if (nextPage <= 1) {
      next.delete("page");
    } else {
      next.set("page", String(nextPage));
    }
    setSearchParams(next);
  };
  const confirmDelete = (item) => {
    if (window.confirm(t("quality.suppressions.deleteConfirm"))) {
      remove.mutate(item.id);
    }
  };

  if (data && !available) {
    return (
      <Panel header={t("quality.suppressions.title")}>
        <EmptyState title={t("quality.suppressions.unavailable")} detail={t("quality.suppressions.unavailableDetail")} />
      </Panel>
    );
  }

  return (
    <div className="flex flex-col gap-4">
      <Panel
        header={
          <span className="flex min-w-0 flex-col">
            <span>{t("quality.suppressions.addTitle")}</span>
            <span className="text-xs font-normal text-faint">{t("quality.suppressions.addHint")}</span>
          </span>
        }
      >
        <form className="grid gap-3 sm:grid-cols-2 xl:grid-cols-[1fr_1.4fr_1.4fr_auto]" onSubmit={submit}>
          <div className="flex min-w-0 flex-col gap-1">
            <Label htmlFor="suppression-rule">{t("quality.suppressions.rule")}</Label>
            <Input
              id="suppression-rule"
              list="secret-suppression-rules"
              placeholder={t("quality.suppressions.rulePlaceholder")}
              value={rule}
              onChange={(event) => setRule(event.target.value)}
            />
          </div>
          <datalist id="secret-suppression-rules">
            {rules.map((name) => (
              <option key={name} value={name} />
            ))}
          </datalist>
          <div className="flex min-w-0 flex-col gap-1">
            <Label htmlFor="suppression-value">{t("quality.suppressions.value")}</Label>
            <Input
              id="suppression-value"
              className="font-mono"
              placeholder={t("quality.suppressions.valuePlaceholder")}
              value={real}
              onChange={(event) => setReal(event.target.value)}
            />
          </div>
          <div className="flex min-w-0 flex-col gap-1">
            <Label htmlFor="suppression-reason">{t("quality.suppressions.reason")}</Label>
            <Input
              id="suppression-reason"
              placeholder={t("quality.suppressions.reasonPlaceholder")}
              value={reason}
              onChange={(event) => setReason(event.target.value)}
            />
          </div>
          <div className="flex items-end">
            <Button variant="primary" type="submit" disabled={add.isPending || !real}>
              {add.isPending ? t("quality.suppressions.adding") : t("quality.suppressions.add")}
            </Button>
          </div>
        </form>
      </Panel>

      <Panel
        header={
          <span className="flex min-w-0 flex-col">
            <span>{t("quality.suppressions.title")}</span>
            <span className="text-xs font-normal text-faint">{t("quality.suppressions.subtitle")}</span>
          </span>
        }
        actions={
          <>
            <Badge tone={total ? "warning" : "default"}>
              {q
                ? t("quality.suppressions.matchCount", { count: total })
                : t("quality.suppressions.count", { count: total })}
            </Badge>
            <Button variant="ghost" size="sm" onClick={() => refresh()}>
              {t("common.refresh")}
            </Button>
            <Pager page={page} totalPages={totalPages} onChange={setPage} />
          </>
        }
      >
        <p className="text-xs text-muted-foreground">{t("quality.suppressions.hint")}</p>

        {suppressions.error ? (
          <ErrorRegion
            title={t("quality.suppressions.loadError")}
            detail={suppressions.error}
            onRetry={() => refresh()}
            retryLabel={t("quality.retry")}
          />
        ) : null}
        {suppressions.loading && !data ? (
          <LoadingRegion label={t("quality.suppressions.loading")} rows={6} columns={3} />
        ) : null}

        {data && available ? (
          <>
            <form className="mt-3 flex flex-wrap items-center gap-2 border-t border-border-subtle pt-3" onSubmit={applySearch}>
              <Input
                className="w-[260px] min-w-[200px]"
                type="search"
                placeholder={t("quality.suppressions.searchPlaceholder")}
                value={query}
                onChange={(event) => setQuery(event.target.value)}
              />
              <Button variant="ghost" type="submit">
                {t("quality.suppressions.search")}
              </Button>
              <Button variant="subtle" type="button" onClick={resetSearch}>
                {t("common.reset")}
              </Button>
            </form>

            {items.length ? (
              <ul className="mt-3 divide-y divide-border-subtle border-t border-border-subtle">
                {items.map((item) => (
                  <li className="flex flex-col gap-2 py-3" key={item.id}>
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <div className="flex min-w-0 items-baseline gap-2">
                        <strong className="truncate font-mono text-sm font-medium text-foreground">
                          {item.rule || t("quality.suppressions.allRules")}
                        </strong>
                        <span className="truncate text-xs text-faint">{item.reason || t("quality.suppressions.noReason")}</span>
                      </div>
                      <div className="flex flex-wrap items-center gap-1.5">
                        <Badge>#{item.id}</Badge>
                        {item.decode_error ? <Badge tone="danger">{t("quality.suppressions.decodeErrorTag")}</Badge> : null}
                        <Badge>{formatDateTime(item.created_at)}</Badge>
                        <Button variant="danger" size="sm" disabled={busyID === item.id} onClick={() => confirmDelete(item)}>
                          <Trash2 size={13} aria-hidden="true" />
                          <span>{t("quality.suppressions.delete")}</span>
                        </Button>
                      </div>
                    </div>
                    {item.decode_error ? (
                      <p className="text-xs text-danger">{t("quality.suppressions.decodeError")}</p>
                    ) : (
                      <div className="flex min-w-0 flex-col gap-1">
                        <span className="text-label font-semibold tracking-[0.08em] text-faint uppercase">
                          {t("quality.suppressions.valueLabel")}
                        </span>
                        <code className="overflow-auto rounded-md border border-border-subtle bg-[var(--surface-inset)] p-2 font-mono text-xs break-all whitespace-pre-wrap text-muted-foreground">
                          {item.real}
                        </code>
                      </div>
                    )}
                  </li>
                ))}
              </ul>
            ) : (
              <EmptyState
                title={q ? t("quality.suppressions.emptySearch") : t("quality.suppressions.empty")}
                detail={t("quality.suppressions.emptyDetail")}
                action={
                  q ? (
                    <Button variant="ghost" size="sm" onClick={resetSearch}>
                      {t("common.reset")}
                    </Button>
                  ) : null
                }
              />
            )}
          </>
        ) : null}
      </Panel>
    </div>
  );
}
