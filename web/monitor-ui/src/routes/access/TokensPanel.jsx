import React, { useEffect, useMemo, useRef, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Check, Copy, Plus, X } from "lucide-react";
import { toast } from "sonner";
import { Button } from "../../components/ui/button";
import { Badge } from "../../components/ui/badge";
import { Input } from "../../components/ui/input";
import { Panel } from "../../components/ui/surface";
import { Dialog, DialogClose, DialogContent, DialogFooter, DialogHeader, DialogTitle } from "../../components/ui/dialog";
import { StatCard } from "../../components/common/Display";
import { EmptyState } from "../../components/common/EmptyState";
import { SkeletonRows } from "../../components/ui/skeleton";
import { ErrorRegion } from "../../components/ui/states";
import { useJSON } from "../../hooks/useJSON";
import { useRefresh } from "../../hooks/useRefresh";
import { apiPaths, apiURL, deleteJSON, postJSON, requestJSON } from "../../lib/api";
import { copyText } from "../../lib/clipboard";
import { useI18n } from "../../lib/i18n";
import { useWriteMutation } from "../../lib/mutations";
import { formatDateTime } from "../../lib/monitor";

// The only scope a Monitor-issued token can carry. It is still stored with the
// token, but it is not a choice and not worth a column: every row would read the
// same word.
const TOKEN_SCOPE = "api";

const TABLE_HEAD = "border-b border-border-subtle bg-secondary px-3 py-2 text-left text-label font-semibold tracking-[0.08em] text-faint uppercase";
const TABLE_CELL = "border-b border-border-subtle px-3 py-2 text-sm text-foreground";

export function TokensPanel() {
  const refresh = useRefresh();
  const queryClient = useQueryClient();
  const { t } = useI18n();
  const [createOpen, setCreateOpen] = useState(false);
  const [showAll, setShowAll] = useState(false);
  const tokens = useJSON(apiPaths.authTokens, []);
  const items = tokens.data?.items || [];
  const visibleItems = showAll ? items : items.filter((item) => item.status === "active");
  const summary = useMemo(() => summarizeTokens(items), [items]);

  const revokeToken = useWriteMutation({
    mutationFn: ({ tokenID }) => requestJSON(`${apiPaths.authTokens}/${encodeURIComponent(tokenID)}`, { method: "DELETE" }),
    error: "tokens.revokeError",
    onSuccess: refresh,
  });

  const deleteToken = useWriteMutation({
    mutationFn: ({ tokenID }) => deleteJSON(apiURL(`${apiPaths.authTokens}/${encodeURIComponent(tokenID)}`, { delete: "1" })),
    error: "tokens.deleteError",
    onSuccess: refresh,
  });

  const confirmDelete = (item) => {
    if (window.confirm(t("tokens.deleteConfirm", { name: item.name || item.id }))) {
      deleteToken.mutate({ tokenID: item.id });
    }
  };

  const busyToken = revokeToken.isPending ? revokeToken.variables?.tokenID : deleteToken.isPending ? deleteToken.variables?.tokenID : 0;

  return (
    <>
      <section className="grid grid-cols-2 gap-3 xl:grid-cols-4" aria-label={t("tokens.title")}>
        <StatCard label={t("common.total")} value={summary.total} />
        <StatCard label={t("common.active")} value={summary.active} accent="accent-green" />
        <StatCard label={t("common.expired")} value={summary.expired} accent={summary.expired ? "accent-gold" : ""} />
        <StatCard label={t("common.revoked")} value={summary.revoked} accent={summary.revoked ? "accent-red" : ""} />
      </section>

      <Panel
        header={showAll ? t("tokens.allTokens") : t("tokens.activeTokens")}
        actions={
          <>
            <Badge>{t("tokens.activeBadge", { count: summary.active })}</Badge>
            <Badge>{t("tokens.totalBadge", { count: summary.total })}</Badge>
            <Button variant={showAll ? "primary" : "ghost"} type="button" onClick={() => setShowAll((value) => !value)}>
              {showAll ? t("tokens.showActive") : t("tokens.showAll")}
            </Button>
            <Button variant="primary" type="button" onClick={() => setCreateOpen(true)}>
              <Plus size={15} aria-hidden="true" />
              <span>{t("tokens.create")}</span>
            </Button>
          </>
        }
      >
        <p className="m-0 text-xs leading-relaxed text-muted-foreground">{t("tokens.lifecycleHint")}</p>
        {tokens.error ? (
          <ErrorRegion
            title={t("tokens.loadError")}
            detail={tokens.error}
            onRetry={() => queryClient.invalidateQueries({ queryKey: ["GET", apiPaths.authTokens] })}
            retryLabel={t("common.refresh")}
          />
        ) : null}
        {tokens.loading && !tokens.data ? (
          <div role="status" aria-busy="true" aria-label={t("tokens.loading")}>
            <SkeletonRows rows={5} columns={5} rowHeight={36} />
          </div>
        ) : null}
        {tokens.data ? (
          <TokenTable items={visibleItems} busyToken={busyToken} onRevoke={(tokenID) => revokeToken.mutate({ tokenID })} onDelete={confirmDelete} />
        ) : null}
      </Panel>

      {createOpen ? <CreateTokenDialog onClose={() => setCreateOpen(false)} onCreated={refresh} /> : null}
    </>
  );
}

/**
 * The create form lives in a dialog rather than on the page. Creating a token is
 * a rare, deliberate act, and the always-mounted card it used to be pushed the
 * token list - the thing a reader actually comes back for - below the fold.
 *
 * On success the form is replaced by the secret itself, because the raw token is
 * shown exactly once. The dialog stays open until it is dismissed, so the copy
 * button never disappears out from under the reader.
 */
function CreateTokenDialog({ onClose, onCreated }) {
  const { t } = useI18n();
  const [name, setName] = useState("local-dev");
  const [expiresAt, setExpiresAt] = useState("");
  const [created, setCreated] = useState(null);
  // The floor of the picker is fixed when the dialog opens; recomputing it on
  // every render would move the minimum under the reader as the clock ticks.
  const minimumExpiry = useMemo(() => toLocalDateTimeInput(new Date(Date.now() + 60_000)), []);

  const createToken = useWriteMutation({
    // The API still speaks a Go duration. The reader picks an instant and the
    // dialog turns it into the time left; empty means a token that never expires.
    mutationFn: () => postJSON(apiPaths.authTokens, { name, scope: TOKEN_SCOPE, ttl: ttlFromExpiresAt(expiresAt) }),
    error: "tokens.createError",
    onSuccess: (payload) => {
      setCreated(payload);
      onCreated?.();
    },
  });

  const submit = (event) => {
    event.preventDefault();
    if (expiresAt && !(new Date(expiresAt).getTime() > Date.now())) {
      toast.error(t("tokens.expiryInPast"));
      return;
    }
    createToken.mutate();
  };

  return (
    <Dialog open onOpenChange={(next) => (next ? undefined : onClose())}>
      <DialogContent className="w-[min(560px,94vw)]">
        {created?.token ? (
          <>
            <DialogHeader>
              <div>
                <p className="m-0 text-label font-semibold tracking-[0.08em] text-faint uppercase">{t("tokens.title")}</p>
                <DialogTitle>{t("tokens.createdTitle")}</DialogTitle>
              </div>
              <DialogClose asChild>
                <Button variant="default" size="icon" type="button" aria-label={t("common.close")}>
                  <X size={14} aria-hidden="true" />
                </Button>
              </DialogClose>
            </DialogHeader>
            <TokenSecret token={created.token} prefix={created.prefix} />
            <DialogFooter>
              <Button variant="primary" type="button" onClick={onClose}>{t("tokens.done")}</Button>
            </DialogFooter>
          </>
        ) : (
          <form onSubmit={submit}>
            <DialogHeader>
              <div>
                <p className="m-0 text-label font-semibold tracking-[0.08em] text-faint uppercase">{t("tokens.title")}</p>
                <DialogTitle>{t("tokens.create")}</DialogTitle>
              </div>
              <DialogClose asChild>
                <Button variant="default" size="icon" type="button" aria-label={t("common.close")}>
                  <X size={14} aria-hidden="true" />
                </Button>
              </DialogClose>
            </DialogHeader>
            <div className="flex flex-col gap-3">
              <label className="flex flex-col gap-1" htmlFor="token-name">
                <span className="text-xs font-medium text-muted-foreground">{t("tokens.name")}</span>
                <Input id="token-name" type="text" value={name} onChange={(event) => setName(event.target.value)} placeholder={t("tokens.namePlaceholder")} autoComplete="off" />
              </label>
              <label className="flex flex-col gap-1" htmlFor="token-expiry">
                <span className="text-xs font-medium text-muted-foreground">{t("tokens.expires")}</span>
                <Input id="token-expiry" type="datetime-local" min={minimumExpiry} value={expiresAt} onChange={(event) => setExpiresAt(event.target.value)} />
              </label>
              <p className="m-0 text-xs text-muted-foreground">{t("tokens.expiresHint")}</p>
            </div>
            <DialogFooter>
              <Button variant="ghost" type="button" onClick={onClose}>{t("providers.cancel")}</Button>
              <Button variant="primary" type="submit" disabled={createToken.isPending}>{createToken.isPending ? t("tokens.creating") : t("tokens.generate")}</Button>
            </DialogFooter>
          </form>
        )}
      </DialogContent>
    </Dialog>
  );
}

/**
 * The one-time secret with its copy button.
 *
 * `select-all` on the code box means a single click selects the whole token, so
 * a console on a plain-HTTP origin - where the clipboard API does not exist and
 * the fallback can still be blocked - always leaves a manual Ctrl+C as the last
 * resort.
 */
function TokenSecret({ token, prefix }) {
  const { t } = useI18n();
  const [copied, setCopied] = useState(false);
  const codeRef = useRef(null);
  const resetTimer = useRef(0);

  useEffect(() => () => window.clearTimeout(resetTimer.current), []);

  const copy = async () => {
    if (await copyText(token)) {
      setCopied(true);
      window.clearTimeout(resetTimer.current);
      resetTimer.current = window.setTimeout(() => setCopied(false), 2000);
      return;
    }
    selectContents(codeRef.current);
    toast.error(t("tokens.copyFailed"));
  };

  return (
    <div className="flex flex-col gap-2">
      <span className="text-xs text-muted-foreground">{t("tokens.shownOnce")}</span>
      <div className="flex min-w-0 items-center gap-2 rounded-md border border-border-subtle bg-[var(--surface-inset)] p-2">
        <code ref={codeRef} className="min-w-0 flex-1 overflow-x-auto font-mono text-sm break-all select-all text-foreground">{token}</code>
        <Button variant="primary" type="button" onClick={copy}>
          {copied ? <Check size={14} aria-hidden="true" /> : <Copy size={14} aria-hidden="true" />}
          <span>{copied ? t("common.copied") : t("common.copy")}</span>
        </Button>
      </div>
      <small className="text-xs leading-relaxed text-muted-foreground">{t("tokens.prefixStored", { prefix: prefix || "-" })}</small>
    </div>
  );
}

function TokenTable({ items, busyToken, onRevoke, onDelete }) {
  const { t } = useI18n();
  if (!items.length) {
    return <EmptyState title={t("tokens.noTokens")} detail={t("tokens.noTokensDetail")} />;
  }
  return (
    <div className="overflow-auto rounded-lg border border-border-subtle">
      <table className="w-full min-w-[860px] border-collapse">
        <thead>
          <tr>
            <th className={TABLE_HEAD}>{t("tokens.name")}</th>
            <th className={TABLE_HEAD}>{t("tokens.prefix")}</th>
            <th className={TABLE_HEAD}>{t("common.status")}</th>
            <th className={TABLE_HEAD}>{t("common.created")}</th>
            <th className={TABLE_HEAD}>{t("tokens.expires")}</th>
            <th className={TABLE_HEAD}>{t("tokens.lastUsed")}</th>
            <th className={TABLE_HEAD}>{t("common.actions")}</th>
          </tr>
        </thead>
        <tbody>
          {items.map((item) => (
            <tr key={item.id}>
              <td className={TABLE_CELL}><strong className="font-medium">{item.name || "api-token"}</strong></td>
              <td className={`${TABLE_CELL} font-mono text-xs`}>{item.prefix || "-"}</td>
              <td className={TABLE_CELL}>
                <Badge tone={statusTone(item.status)}>{t(`tokens.status.${item.status || "unknown"}`)}</Badge>
              </td>
              <td className={`${TABLE_CELL} tabular-nums`}>{formatDateTime(item.created_at)}</td>
              <td className={`${TABLE_CELL} tabular-nums`}>{item.expires_at ? formatDateTime(item.expires_at) : t("common.never")}</td>
              <td className={`${TABLE_CELL} tabular-nums`}>{item.last_used_at ? formatDateTime(item.last_used_at) : t("common.never")}</td>
              <td className={TABLE_CELL}>
                <div className="flex flex-wrap items-center gap-2">
                  <Button variant="ghost" size="sm" type="button" disabled={item.status !== "active" || busyToken === item.id} onClick={() => onRevoke(item.id)}>
                    {busyToken === item.id ? t("tokens.revoking") : t("tokens.revoke")}
                  </Button>
                  <Button variant="ghost" size="sm" type="button" disabled={busyToken === item.id} onClick={() => onDelete(item)}>
                    {busyToken === item.id ? t("tokens.deleting") : t("tokens.delete")}
                  </Button>
                </div>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

function summarizeTokens(items) {
  return items.reduce(
    (summary, item) => {
      summary.total += 1;
      if (item.status === "active") {
        summary.active += 1;
      } else if (item.status === "expired") {
        summary.expired += 1;
      } else if (item.status === "revoked") {
        summary.revoked += 1;
      }
      return summary;
    },
    { total: 0, active: 0, expired: 0, revoked: 0 },
  );
}

function statusTone(status) {
  switch (status) {
    case "active":
      return "success";
    case "expired":
      return "warning";
    case "revoked":
      return "danger";
    default:
      return "default";
  }
}

/**
 * The picked instant as the Go duration the API expects, or "" for "never
 * expires". The value is a whole number of seconds, which `time.ParseDuration`
 * reads directly.
 */
function ttlFromExpiresAt(value) {
  if (!value) {
    return "";
  }
  const target = new Date(value).getTime();
  if (!Number.isFinite(target)) {
    return "";
  }
  const seconds = Math.round((target - Date.now()) / 1000);
  return seconds > 0 ? `${seconds}s` : "";
}

/** A `datetime-local` value: local time, minutes precision, no time zone. */
function toLocalDateTimeInput(date) {
  const pad = (value) => String(value).padStart(2, "0");
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}T${pad(date.getHours())}:${pad(date.getMinutes())}`;
}

function selectContents(node) {
  if (!node || typeof window === "undefined" || typeof window.getSelection !== "function") {
    return;
  }
  const range = document.createRange();
  range.selectNodeContents(node);
  const selection = window.getSelection();
  selection.removeAllRanges();
  selection.addRange(range);
}
