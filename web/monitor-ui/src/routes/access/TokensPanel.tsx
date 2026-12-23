import { Check, Copy, Plus } from "lucide-react";
import { type FormEvent, useEffect, useMemo, useRef, useState } from "react";
import { InlineTag, type InlineTagTone } from "@/components/patterns/badges";
import { useConfirm } from "@/components/patterns/confirm-dialog";
import { EmptyState } from "@/components/patterns/empty-state";
import { Panel } from "@/components/patterns/panel";
import { Stat, StatStrip } from "@/components/patterns/stat-strip";
import { Button } from "@/components/ui/button";
import { Dialog, DialogClose, DialogContent, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { toast } from "@/components/ui/sonner";
import { useJSON } from "@/hooks/useJSON";
import { useRefresh } from "@/hooks/useRefresh";
import { apiPaths, apiURL, deleteJSON, postJSON, requestJSON } from "@/lib/api";
import { copyText } from "@/lib/clipboard";
import { useI18n } from "@/lib/i18n";
import { formatDateTime } from "@/lib/monitor";
import { useWriteMutation } from "@/lib/mutations";
import { parseAllowedModels, parseRPMLimit, tokenPolicyView } from "@/lib/tokenPolicy";
import { cn } from "@/lib/utils";

// The only scope a Monitor-issued token can carry. It is still stored with the
// token, but it is not a choice and not worth a column: every row would read the
// same word.
const TOKEN_SCOPE = "api";

/*
 * The utilities this panel repeats, kept together because the table, the summary
 * strip and the create dialog all draw the same surface language. Every legacy
 * class token stays on its element: the smoke suite queries `.token-table-head`,
 * `.token-row` and `.token-secret-value`, and those hooks are not utilities.
 */
const MUTED = "m-0 text-xs leading-relaxed text-muted-foreground";
const BADGE =
  "badge inline-flex min-h-[26px] items-center rounded-pill border border-border-subtle bg-secondary px-3 font-sans text-xs leading-none font-medium whitespace-nowrap text-muted-foreground";
const DIALOG =
  "flex max-h-[86vh] w-[520px] max-w-[92vw] flex-col gap-4 overflow-y-auto rounded-xl border border-border-subtle bg-card p-5 text-foreground shadow-lg";
const DIALOG_HEAD = "mb-0 flex flex-wrap items-start justify-between gap-3";
const DIALOG_FOOT = "mt-0 flex flex-wrap items-center justify-end gap-2";
const UPPER_LABEL = "m-0 text-label font-semibold uppercase tracking-[0.08em] text-faint";
const FORM_GRID = "grid grid-cols-1 gap-3.5";
const FIELD = "grid min-w-0 gap-1.5 font-sans text-xs font-medium text-muted-foreground";
const FIELD_HINT = "m-0 text-xs leading-relaxed text-muted-foreground";
const TOKEN_RESULT = "token-result grid gap-2 rounded-lg border border-border-subtle bg-secondary p-3.5";
const TOKEN_SECRET = "token-secret flex items-stretch gap-2.5";
const TOKEN_SECRET_VALUE =
  "token-secret-value min-w-0 flex-1 rounded-md border border-border bg-input px-3 py-2.5 font-mono text-sm break-words text-foreground select-all";
/*
 * The token list keeps its eight columns on a wide screen and collapses to one
 * card-like row per token below 900px, which is the breakpoint the legacy sheet
 * used. The columns are all `minmax(0, …)` so a long date, prefix or model
 * allow-list wraps instead of widening the panel.
 */
const TOKEN_COLUMNS =
  "min-[901px]:grid-cols-[minmax(0,1.1fr)_minmax(0,0.9fr)_minmax(0,0.6fr)_minmax(0,1.3fr)_minmax(0,0.9fr)_minmax(0,0.9fr)_minmax(0,0.9fr)_auto]";
const TOKEN_TABLE =
  "token-table grid overflow-hidden rounded-xl border border-border-subtle bg-card max-[900px]:gap-2.5 max-[900px]:rounded-none max-[900px]:border-0 max-[900px]:bg-transparent";
const TOKEN_HEAD = cn(
  "token-table-head hidden items-center gap-3 border-b border-border-subtle bg-secondary px-4 py-3 font-sans text-label leading-none font-semibold tracking-[0.08em] uppercase text-faint min-[901px]:grid",
  TOKEN_COLUMNS,
);
const TOKEN_ROW = cn(
  "token-row grid min-w-0 items-center gap-3 border-b border-border-subtle px-4 py-3 transition-colors hover:bg-accent/40 min-[901px]:last:border-b-0",
  "max-[900px]:rounded-xl max-[900px]:border max-[900px]:border-border-subtle max-[900px]:bg-card",
  TOKEN_COLUMNS,
);
const TOKEN_CELL = "min-w-0 text-xs leading-relaxed break-words text-muted-foreground";

type AuthToken = {
  id: string;
  name?: string;
  prefix?: string;
  scope?: string;
  allowed_models?: string[] | null;
  rpm_limit?: number | null;
  status?: string;
  created_at: string;
  expires_at?: string;
  last_used_at?: string;
};

type TokenList = { items: AuthToken[] | null };

type CreatedToken = { token: string; prefix?: string };

export function TokensPanel() {
  const refresh = useRefresh();
  const { t } = useI18n();
  const confirm = useConfirm();
  const [createOpen, setCreateOpen] = useState(false);
  const [showAll, setShowAll] = useState(false);
  const tokens = useJSON<TokenList>(apiPaths.authTokens, []);
  const items = tokens.data?.items ?? [];
  const visibleItems = showAll ? items : items.filter((item) => item.status === "active");
  const summary = useMemo(() => summarizeTokens(items), [items]);

  const revokeToken = useWriteMutation({
    mutationFn: ({ tokenID }: { tokenID: string }) =>
      requestJSON(`${apiPaths.authTokens}/${encodeURIComponent(tokenID)}`, { method: "DELETE" }),
    error: "tokens.revokeError",
    onSuccess: refresh,
  });

  const deleteToken = useWriteMutation({
    mutationFn: ({ tokenID }: { tokenID: string }) =>
      deleteJSON(apiURL(`${apiPaths.authTokens}/${encodeURIComponent(tokenID)}`, { delete: "1" })),
    error: "tokens.deleteError",
    onSuccess: refresh,
  });

  const confirmDelete = async (item: AuthToken) => {
    if (!(await confirm({ title: t("tokens.deleteConfirm", { name: item.name || item.id }), tone: "danger" }))) return;
    deleteToken.mutate({ tokenID: item.id });
  };

  const busyToken = revokeToken.isPending ? revokeToken.variables?.tokenID : deleteToken.isPending ? deleteToken.variables?.tokenID : "";

  return (
    <>
      <StatStrip columns={4} className="hero-grid-compact token-summary-grid mb-0">
        <Stat label={t("common.total")} value={summary.total} />
        <Stat label={t("common.active")} value={summary.active} tone="success" />
        <Stat label={t("common.expired")} value={summary.expired} tone={summary.expired ? "warning" : "default"} />
        <Stat label={t("common.revoked")} value={summary.revoked} tone={summary.revoked ? "danger" : "default"} />
      </StatStrip>

      <Panel
        title={
          <h2 className="m-0 text-base font-semibold text-foreground">{showAll ? t("tokens.allTokens") : t("tokens.activeTokens")}</h2>
        }
        actions={
          <>
            <span className={BADGE}>{t("tokens.activeBadge", { count: summary.active })}</span>
            <span className={BADGE}>{t("tokens.totalBadge", { count: summary.total })}</span>
            <Button variant={showAll ? "primary" : "ghost"} type="button" onClick={() => setShowAll((value) => !value)}>
              {showAll ? t("tokens.showActive") : t("tokens.showAll")}
            </Button>
            <Button variant="primary" className="icon-text-button" type="button" onClick={() => setCreateOpen(true)}>
              <Plus size={16} aria-hidden="true" />
              <span>{t("tokens.create")}</span>
            </Button>
          </>
        }
      >
        <p className={`${MUTED} system-note`}>{t("tokens.lifecycleHint")}</p>
        {tokens.error ? <EmptyState title={t("tokens.loadError")} detail={tokens.error} tone="danger" /> : null}
        {tokens.loading && !tokens.data ? <EmptyState title={t("tokens.loading")} detail={t("tokens.loadingDetail")} /> : null}
        {tokens.data ? (
          <TokenTable
            items={visibleItems}
            busyToken={busyToken ?? ""}
            onRevoke={(tokenID) => revokeToken.mutate({ tokenID })}
            onDelete={(item) => {
              void confirmDelete(item);
            }}
          />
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
function CreateTokenDialog({ onClose, onCreated }: { onClose: () => void; onCreated?: () => void }) {
  const { t } = useI18n();
  const [name, setName] = useState("local-dev");
  const [expiresAt, setExpiresAt] = useState("");
  const [allowedModels, setAllowedModels] = useState("");
  const [rpmLimit, setRpmLimit] = useState("");
  const [created, setCreated] = useState<CreatedToken | null>(null);
  // The floor of the picker is fixed when the dialog opens; recomputing it on
  // every render would move the minimum under the reader as the clock ticks.
  const minimumExpiry = useMemo(() => toLocalDateTimeInput(new Date(Date.now() + 60_000)), []);

  const createToken = useWriteMutation({
    // The API still speaks a Go duration. The reader picks an instant and the
    // dialog turns it into the time left; empty means a token that never expires.
    mutationFn: () =>
      postJSON(apiPaths.authTokens, {
        name,
        scope: TOKEN_SCOPE,
        ttl: ttlFromExpiresAt(expiresAt),
        allowed_models: parseAllowedModels(allowedModels),
        rpm_limit: parseRPMLimit(rpmLimit) ?? 0,
      }),
    error: "tokens.createError",
    onSuccess: (payload: CreatedToken | null) => {
      setCreated(payload);
      onCreated?.();
    },
  });

  const submit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (expiresAt && !(new Date(expiresAt).getTime() > Date.now())) {
      toast.error(t("tokens.expiryInPast"));
      return;
    }
    if (parseRPMLimit(rpmLimit) === null) {
      toast.error(t("tokens.rpmInvalid"));
      return;
    }
    createToken.mutate();
  };

  return (
    <Dialog open onOpenChange={(next) => (next ? undefined : onClose())}>
      <DialogContent className={cn(DIALOG, "token-create-modal")}>
        {created?.token ? (
          <>
            <DialogHeader className={DIALOG_HEAD}>
              <div>
                <p className={`${UPPER_LABEL} eyebrow`}>{t("tokens.title")}</p>
                <DialogTitle>{t("tokens.createdTitle")}</DialogTitle>
              </div>
              <DialogClose asChild>
                <Button variant="default" size="icon" type="button" aria-label={t("common.close")}>
                  x
                </Button>
              </DialogClose>
            </DialogHeader>
            <TokenSecret token={created.token} prefix={created.prefix} />
            <DialogFooter className={DIALOG_FOOT}>
              <Button variant="primary" type="button" onClick={onClose}>
                {t("tokens.done")}
              </Button>
            </DialogFooter>
          </>
        ) : (
          <form className="flex flex-col gap-4" onSubmit={submit}>
            <DialogHeader className={DIALOG_HEAD}>
              <div>
                <p className={`${UPPER_LABEL} eyebrow`}>{t("tokens.title")}</p>
                <DialogTitle>{t("tokens.create")}</DialogTitle>
              </div>
              <DialogClose asChild>
                <Button variant="default" size="icon" type="button" aria-label={t("common.close")}>
                  x
                </Button>
              </DialogClose>
            </DialogHeader>
            <div className={`${FORM_GRID} token-create-form`}>
              <label className={`${FIELD} token-field`} htmlFor="token-name">
                <span>{t("tokens.name")}</span>
                <Input
                  id="token-name"
                  type="text"
                  value={name}
                  onChange={(event) => setName(event.target.value)}
                  placeholder={t("tokens.namePlaceholder")}
                  autoComplete="off"
                />
              </label>
              <label className={`${FIELD} token-field`} htmlFor="token-expiry">
                <span>{t("tokens.expires")}</span>
                <Input
                  id="token-expiry"
                  type="datetime-local"
                  min={minimumExpiry}
                  value={expiresAt}
                  onChange={(event) => setExpiresAt(event.target.value)}
                />
              </label>
              <p className={`${FIELD_HINT} token-field-hint`}>{t("tokens.expiresHint")}</p>
              <label className={`${FIELD} token-field`} htmlFor="token-allowed-models">
                <span>{t("tokens.allowedModels")}</span>
                <Input
                  id="token-allowed-models"
                  type="text"
                  value={allowedModels}
                  onChange={(event) => setAllowedModels(event.target.value)}
                  placeholder={t("tokens.allowedModelsPlaceholder")}
                  autoComplete="off"
                />
              </label>
              <label className={`${FIELD} token-field`} htmlFor="token-rpm-limit">
                <span>{t("tokens.rpmLimit")}</span>
                <Input
                  id="token-rpm-limit"
                  type="number"
                  min={0}
                  step={1}
                  inputMode="numeric"
                  value={rpmLimit}
                  onChange={(event) => setRpmLimit(event.target.value)}
                  placeholder={t("tokens.rpmLimitPlaceholder")}
                />
              </label>
              <p className={`${FIELD_HINT} token-field-hint`}>{t("tokens.policyHint")}</p>
            </div>
            <DialogFooter className={DIALOG_FOOT}>
              <Button variant="ghost" type="button" onClick={onClose}>
                {t("providers.cancel")}
              </Button>
              <Button variant="primary" type="submit" disabled={createToken.isPending}>
                {createToken.isPending ? t("tokens.creating") : t("tokens.generate")}
              </Button>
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
 * `user-select: all` on the code box means a single click selects the whole
 * token, so a console on a plain-HTTP origin - where the clipboard API does not
 * exist and the fallback can still be blocked - always leaves a manual Ctrl+C
 * as the last resort.
 */
function TokenSecret({ token, prefix }: { token: string; prefix?: string }) {
  const { t } = useI18n();
  const [copied, setCopied] = useState(false);
  const codeRef = useRef<HTMLElement | null>(null);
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
    <div className={TOKEN_RESULT}>
      <span className="text-sm text-muted-foreground">{t("tokens.shownOnce")}</span>
      <div className={TOKEN_SECRET}>
        <code ref={codeRef} className={TOKEN_SECRET_VALUE}>
          {token}
        </code>
        <Button variant="primary" className="token-copy-button h-auto shrink-0" type="button" onClick={copy}>
          {copied ? <Check size={14} aria-hidden="true" /> : <Copy size={14} aria-hidden="true" />}
          <span>{copied ? t("common.copied") : t("common.copy")}</span>
        </Button>
      </div>
      <small className="text-xs leading-relaxed text-muted-foreground">{t("tokens.prefixStored", { prefix: prefix || "-" })}</small>
    </div>
  );
}

function TokenTable({
  items,
  busyToken,
  onRevoke,
  onDelete,
}: {
  items: AuthToken[];
  busyToken: string;
  onRevoke: (tokenID: string) => void;
  onDelete: (item: AuthToken) => void;
}) {
  const { t } = useI18n();
  if (!items.length) {
    return <EmptyState title={t("tokens.noTokens")} detail={t("tokens.noTokensDetail")} />;
  }
  return (
    <div className={TOKEN_TABLE}>
      <div className={TOKEN_HEAD}>
        <span>{t("tokens.name")}</span>
        <span>{t("tokens.prefix")}</span>
        <span>{t("common.status")}</span>
        <span>{t("tokens.policy")}</span>
        <span>{t("common.created")}</span>
        <span>{t("tokens.expires")}</span>
        <span>{t("tokens.lastUsed")}</span>
        <span>{t("common.actions")}</span>
      </div>
      {items.map((item) => (
        <article className={TOKEN_ROW} key={item.id}>
          <strong className="min-w-0 text-sm font-semibold break-words text-foreground">{item.name || "api-token"}</strong>
          <code className="mono min-w-0 font-mono text-xs break-words text-muted-foreground">{item.prefix || "-"}</code>
          <InlineTag tone={statusTone(item.status)}>{item.status || "unknown"}</InlineTag>
          <TokenPolicyCell item={item} />
          <span className={TOKEN_CELL}>{formatDateTime(item.created_at)}</span>
          <span className={TOKEN_CELL}>{item.expires_at ? formatDateTime(item.expires_at) : t("common.never")}</span>
          <span className={TOKEN_CELL}>{item.last_used_at ? formatDateTime(item.last_used_at) : t("common.never")}</span>
          <div className="action-group flex flex-wrap items-center gap-2 max-[900px]:justify-start min-[901px]:justify-end">
            <Button
              variant="ghost"
              type="button"
              disabled={item.status !== "active" || busyToken === item.id}
              onClick={() => onRevoke(item.id)}
            >
              {busyToken === item.id ? t("tokens.revoking") : t("tokens.revoke")}
            </Button>
            <Button variant="ghost" type="button" disabled={busyToken === item.id} onClick={() => onDelete(item)}>
              {busyToken === item.id ? t("tokens.deleting") : t("tokens.delete")}
            </Button>
          </div>
        </article>
      ))}
    </div>
  );
}

function TokenPolicyCell({ item }: { item: AuthToken }) {
  const { t } = useI18n();
  const { models, rpm } = tokenPolicyView(item);
  return (
    <div className="token-policy flex min-w-0 flex-col gap-0.5">
      <span className={TOKEN_CELL} title={models.length ? models.join(", ") : undefined}>
        {models.length ? models.join(", ") : t("tokens.allModels")}
      </span>
      <span className={TOKEN_CELL}>{rpm > 0 ? t("tokens.rpmPerMinute", { count: rpm }) : t("tokens.rpmUnlimited")}</span>
    </div>
  );
}

function summarizeTokens(items: AuthToken[]) {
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

function statusTone(status?: string): InlineTagTone {
  switch (status) {
    case "active":
      return "green";
    case "expired":
      return "gold";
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
function ttlFromExpiresAt(value: string): string {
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
function toLocalDateTimeInput(date: Date): string {
  const pad = (value: number) => String(value).padStart(2, "0");
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}T${pad(date.getHours())}:${pad(date.getMinutes())}`;
}

function selectContents(node: Node | null) {
  if (!node || typeof window === "undefined" || typeof window.getSelection !== "function") {
    return;
  }
  const range = document.createRange();
  range.selectNodeContents(node);
  const selection = window.getSelection();
  if (!selection) {
    return;
  }
  selection.removeAllRanges();
  selection.addRange(range);
}
