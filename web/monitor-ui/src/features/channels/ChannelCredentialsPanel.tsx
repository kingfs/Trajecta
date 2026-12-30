import { ArrowDown, ArrowUp, LoaderCircle, Pencil, Trash2 } from "lucide-react";
import { type FormEvent, useState } from "react";
import { InlineTag, type InlineTagTone } from "@/components/patterns/badges";
import { useConfirm } from "@/components/patterns/confirm-dialog";
import { EmptyState } from "@/components/patterns/empty-state";
import { Panel } from "@/components/patterns/panel";
import { Switch } from "@/components/patterns/switch-control";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { apiPaths, deleteJSON, type JSONPayload, patchJSON, postJSON, putJSON } from "@/lib/api";
import type { Channel, ChannelCredential } from "@/lib/api/schemas";
import { type Translate, useI18n } from "@/lib/i18n";
import { formatCount, formatDateTime } from "@/lib/monitor";
import { useWriteMutation } from "@/lib/mutations";

/*
 * The channel's API-key pool.
 *
 * The primary key is the channel's existing `api_key` field; it is edited in
 * the channel dialog and appears here read-only so the operator can see the
 * whole pool and the primary key's live routing state. The additional keys are
 * managed in place: add (name optional, key required), edit name or replace the
 * key, toggle, reorder and delete. The panel reads the pool from the channel
 * detail payload and asks the page to refetch after every write, so all rows
 * and the primary key's state come from the server's one consistent view.
 *
 * Plaintext keys never leave the password inputs: every rendered row shows only
 * the server's `api_key_hint`.
 */

const PANEL_TITLE = "m-0 text-base font-semibold text-foreground";
const PANEL_SUBTITLE = "trace-subline m-0 font-normal text-xs leading-relaxed text-muted-foreground";
const CREDENTIAL_ROW = "channel-credential-row grid min-w-0 gap-2.5 rounded-lg border border-border-subtle bg-secondary p-3.5";
const PENDING_SPINNER = "size-4 shrink-0 animate-spin motion-reduce:animate-none";

const STATE_LABEL_KEYS: Record<string, string> = {
  active: "channelDetail.credentialStateActive",
  standby: "channelDetail.credentialStateStandby",
  quota_rested: "channelDetail.credentialStateQuotaRested",
  disabled: "channelDetail.credentialStateDisabled",
};

const STATE_TONES: Record<string, InlineTagTone> = {
  active: "green",
  standby: "accent",
  quota_rested: "gold",
  disabled: "default",
};

export type ChannelCredentialsPanelProps = {
  channelID: string;
  channel: Partial<Channel>;
  credentials?: ChannelCredential[];
  onReload: () => void;
};

/**
 * The primary key row is always present: the backend synthesizes it as
 * `id: "default"` even when the channel has no extra keys. A payload from an
 * older server omits the whole `credentials` list, so it is rebuilt from the
 * channel's `api_key_hint` instead of leaving the panel empty.
 */
function primaryCredential(channel: Partial<Channel>, credentials: ChannelCredential[] | undefined): ChannelCredential {
  const stored = (credentials || []).find((credential) => credential.primary || credential.id === "default");
  if (stored) {
    return stored;
  }
  return {
    id: "default",
    name: "",
    api_key_hint: channel.api_key_hint || "",
    enabled: true,
    position: 0,
    primary: true,
    state: channel.enabled === false ? "disabled" : "active",
  };
}

function extraCredentials(credentials: ChannelCredential[] | undefined): ChannelCredential[] {
  return (credentials || [])
    .filter((credential) => !(credential.primary || credential.id === "default"))
    .slice()
    .sort((left, right) => left.position - right.position);
}

function credentialDisplayName(credential: ChannelCredential, t: Translate): string {
  const name = (credential.name || "").trim();
  if (name) {
    return name;
  }
  return credential.primary ? t("channelDetail.credentialPrimaryTag") : t("channelDetail.credentialUnnamed");
}

function credentialStateMeta(state: string, t: Translate): { label: string; tone: InlineTagTone } {
  const key = STATE_LABEL_KEYS[state];
  return {
    label: key ? t(key) : state || "-",
    tone: STATE_TONES[state] || "default",
  };
}

function CredentialStateTag({ credential }: { credential: ChannelCredential }) {
  const { t } = useI18n();
  const meta = credentialStateMeta(credential.state, t);
  return <InlineTag tone={meta.tone}>{meta.label}</InlineTag>;
}

function CredentialRestNote({ credential }: { credential: ChannelCredential }) {
  const { t } = useI18n();
  if (credential.state !== "quota_rested" || !credential.quota_rest_until) {
    return null;
  }
  return (
    <div className="channel-credential-rest flex min-w-0 flex-wrap items-center gap-1.5 text-xs leading-relaxed text-muted-foreground">
      <InlineTag tone="gold">{t("channelDetail.credentialRestUntil", { time: formatDateTime(credential.quota_rest_until) })}</InlineTag>
      {credential.quota_rest_reason ? (
        <span className="min-w-0 break-words">{t("channelDetail.credentialRestReason", { reason: credential.quota_rest_reason })}</span>
      ) : null}
    </div>
  );
}

function CredentialHint({ credential }: { credential: ChannelCredential }) {
  const { t } = useI18n();
  return (
    <span
      className="channel-credential-hint mono min-w-0 font-mono text-xs break-all text-muted-foreground"
      title={t("channelDetail.credentialHint")}
    >
      {credential.api_key_hint || "-"}
    </span>
  );
}

export function ChannelCredentialsPanel({ channelID, channel, credentials, onReload }: ChannelCredentialsPanelProps) {
  const { t } = useI18n();
  const confirm = useConfirm();
  const primary = primaryCredential(channel, credentials);
  const extras = extraCredentials(credentials);
  const credentialCount = extras.length;
  const [nameDraft, setNameDraft] = useState("");
  const [keyDraft, setKeyDraft] = useState("");
  const [editID, setEditID] = useState("");
  const [editName, setEditName] = useState("");
  const [editKey, setEditKey] = useState("");

  const addCredential = useWriteMutation<JSONPayload, { name: string; api_key: string }>({
    mutationFn: ({ name, api_key }) => postJSON(apiPaths.providerCredentials(channelID), name ? { name, api_key } : { api_key }),
    success: "channelDetail.credentialAdded",
    error: "channelDetail.credentialAddError",
    onSuccess: () => {
      // The key was sent once; clear the form so the plaintext does not linger
      // in component state or the password input after the pool refetches.
      setNameDraft("");
      setKeyDraft("");
      onReload();
    },
  });

  const updateCredential = useWriteMutation<JSONPayload, { credentialID: string; name: string; api_key: string }>({
    mutationFn: ({ credentialID, name, api_key }) => {
      const payload: { name: string; api_key?: string } = { name };
      if (api_key.trim()) {
        payload.api_key = api_key.trim();
      }
      return patchJSON(apiPaths.providerCredential(channelID, credentialID), payload);
    },
    success: "channelDetail.credentialSaved",
    error: "channelDetail.credentialSaveError",
    onSuccess: (_data, variables) => {
      setEditID((current) => (current === variables.credentialID ? "" : current));
      setEditName("");
      setEditKey("");
      onReload();
    },
  });

  const toggleCredential = useWriteMutation<JSONPayload, { credentialID: string; enabled: boolean }>({
    mutationFn: ({ credentialID, enabled }) => patchJSON(apiPaths.providerCredential(channelID, credentialID), { enabled }),
    error: "channelDetail.credentialSaveError",
    onSuccess: onReload,
  });

  const reorderCredentials = useWriteMutation<JSONPayload, { credentialIDs: string[] }>({
    mutationFn: ({ credentialIDs }) => putJSON(apiPaths.providerCredentialOrder(channelID), { credential_ids: credentialIDs }),
    success: "channelDetail.credentialOrderSaved",
    error: "channelDetail.credentialOrderError",
    onSuccess: onReload,
  });

  const deleteCredential = useWriteMutation<JSONPayload, { credentialID: string }>({
    mutationFn: ({ credentialID }) => deleteJSON(apiPaths.providerCredential(channelID, credentialID)),
    success: "channelDetail.credentialDeleted",
    error: "channelDetail.credentialDeleteError",
    onSuccess: (_data, variables) => {
      setEditID((current) => (current === variables.credentialID ? "" : current));
      onReload();
    },
  });

  const submitAdd = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    const apiKey = keyDraft.trim();
    if (!apiKey || addCredential.isPending) {
      return;
    }
    addCredential.mutate({ name: nameDraft.trim(), api_key: apiKey });
  };

  const startEdit = (credential: ChannelCredential) => {
    setEditID(credential.id);
    setEditName(credential.name || "");
    setEditKey("");
  };

  const cancelEdit = () => {
    setEditID("");
    setEditName("");
    setEditKey("");
  };

  const submitEdit = (event: FormEvent<HTMLFormElement>, credentialID: string) => {
    event.preventDefault();
    if (!credentialID || updateCredential.isPending) {
      return;
    }
    updateCredential.mutate({ credentialID, name: editName.trim(), api_key: editKey.trim() });
  };

  const moveCredential = (credentialID: string, direction: -1 | 1) => {
    if (reorderCredentials.isPending) {
      return;
    }
    const index = extras.findIndex((credential) => credential.id === credentialID);
    const target = index + direction;
    if (index < 0 || target < 0 || target >= extras.length) {
      return;
    }
    const next = [...extras];
    const [moved] = next.splice(index, 1);
    if (!moved) {
      return;
    }
    next.splice(target, 0, moved);
    reorderCredentials.mutate({ credentialIDs: next.map((credential) => credential.id) });
  };

  const confirmDelete = async (credential: ChannelCredential) => {
    const label = credentialDisplayName(credential, t);
    const confirmed = await confirm({
      title: t("channelDetail.credentialDeleteConfirm", { name: label }),
      description: t("channelDetail.credentialDeleteConfirmDetail", { hint: credential.api_key_hint || "-" }),
      tone: "danger",
    });
    if (!confirmed) {
      return;
    }
    deleteCredential.mutate({ credentialID: credential.id });
  };

  return (
    <Panel
      className="channel-credentials-panel"
      title={
        <div className="grid gap-1">
          <h2 className={PANEL_TITLE}>{t("channelDetail.credentialsTitle")}</h2>
          <p className={PANEL_SUBTITLE}>{t("channelDetail.credentialsSubtitle")}</p>
        </div>
      }
      actions={
        <div className="trace-tag-group flex flex-wrap items-center gap-1.5">
          <InlineTag>
            {t(credentialCount === 1 ? "channelDetail.credentialCountOne" : "channelDetail.credentialCount", {
              count: formatCount(credentialCount),
            })}
          </InlineTag>
        </div>
      }
    >
      <div className="channel-credential-list grid gap-2.5">
        <div
          className={`${CREDENTIAL_ROW} channel-credential-primary`}
          data-credential-id={primary.id}
          data-credential-state={primary.state}
        >
          <div className="flex min-w-0 flex-wrap items-start justify-between gap-3">
            <div className="grid min-w-0 gap-1">
              <div className="flex min-w-0 flex-wrap items-center gap-1.5">
                <strong className="min-w-0 break-words text-sm font-semibold text-foreground">{credentialDisplayName(primary, t)}</strong>
                {primary.name?.trim() ? <InlineTag tone="accent">{t("channelDetail.credentialPrimaryTag")}</InlineTag> : null}
                <CredentialStateTag credential={primary} />
              </div>
              <CredentialHint credential={primary} />
            </div>
          </div>
          <CredentialRestNote credential={primary} />
          <p className={PANEL_SUBTITLE}>{t("channelDetail.credentialPrimaryHint")}</p>
        </div>

        {extras.map((credential, index) => {
          const label = credentialDisplayName(credential, t);
          const updating = updateCredential.isPending && updateCredential.variables?.credentialID === credential.id;
          const toggling = toggleCredential.isPending && toggleCredential.variables?.credentialID === credential.id;
          const deleting = deleteCredential.isPending && deleteCredential.variables?.credentialID === credential.id;
          const rowBusy = updating || toggling || deleting || reorderCredentials.isPending;
          const pendingOrder = reorderCredentials.isPending ? reorderCredentials.variables?.credentialIDs : undefined;
          const pendingMoveIndex = pendingOrder ? pendingOrder.indexOf(credential.id) : -1;
          const movingUp = pendingMoveIndex >= 0 && pendingMoveIndex < index;
          const movingDown = pendingMoveIndex >= 0 && pendingMoveIndex > index;
          const editing = editID === credential.id;
          return (
            <div
              className={CREDENTIAL_ROW}
              data-credential-id={credential.id}
              data-credential-state={credential.state}
              aria-busy={rowBusy ? "true" : "false"}
              key={credential.id}
            >
              {editing ? (
                <form className="grid min-w-0 gap-2.5" onSubmit={(event) => submitEdit(event, credential.id)}>
                  <div className="flex min-w-0 flex-wrap items-center justify-between gap-2">
                    <strong className="min-w-0 break-words text-sm font-semibold text-foreground">{label}</strong>
                    <CredentialHint credential={credential} />
                  </div>
                  <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
                    <label
                      className="grid gap-1.5 text-xs leading-relaxed text-muted-foreground"
                      htmlFor={`channel-credential-name-${credential.id}`}
                    >
                      {t("channelDetail.credentialNameLabel")}
                      <Input
                        id={`channel-credential-name-${credential.id}`}
                        value={editName}
                        onChange={(event) => setEditName(event.target.value)}
                        placeholder={t("channelDetail.credentialNamePlaceholder")}
                        disabled={rowBusy}
                        autoComplete="off"
                      />
                    </label>
                    <label
                      className="grid gap-1.5 text-xs leading-relaxed text-muted-foreground"
                      htmlFor={`channel-credential-key-${credential.id}`}
                    >
                      {t("channelDetail.credentialReplacementKeyLabel")}
                      <Input
                        id={`channel-credential-key-${credential.id}`}
                        type="password"
                        value={editKey}
                        onChange={(event) => setEditKey(event.target.value)}
                        placeholder={t("channelDetail.credentialEditKeyPlaceholder")}
                        disabled={rowBusy}
                        autoComplete="new-password"
                        spellCheck={false}
                      />
                    </label>
                  </div>
                  <p className={PANEL_SUBTITLE}>{t("channelDetail.credentialReplaceHint")}</p>
                  <div className="flex flex-wrap items-center gap-2">
                    <Button variant="primary" size="sm" type="submit" disabled={rowBusy}>
                      {updating ? <LoaderCircle className={PENDING_SPINNER} aria-hidden="true" /> : null}
                      {updating ? t("common.saving") : t("common.save")}
                    </Button>
                    <Button variant="ghost" size="sm" type="button" onClick={cancelEdit} disabled={rowBusy}>
                      {t("common.cancel")}
                    </Button>
                  </div>
                </form>
              ) : (
                <>
                  <div className="flex min-w-0 flex-wrap items-start justify-between gap-3">
                    <div className="grid min-w-0 gap-1">
                      <div className="flex min-w-0 flex-wrap items-center gap-1.5">
                        <strong className="min-w-0 break-words text-sm font-semibold text-foreground">{label}</strong>
                        <CredentialStateTag credential={credential} />
                      </div>
                      <CredentialHint credential={credential} />
                    </div>
                    <div className="action-group flex flex-wrap items-center justify-end gap-2">
                      {toggling ? <LoaderCircle className={PENDING_SPINNER} aria-hidden="true" /> : null}
                      <Switch
                        checked={Boolean(credential.enabled)}
                        onChange={(enabled) => toggleCredential.mutate({ credentialID: credential.id, enabled })}
                        disabled={rowBusy}
                        label={t("channelDetail.credentialToggleAria", { name: label })}
                      />
                      <Button
                        variant="default"
                        size="icon"
                        type="button"
                        onClick={() => startEdit(credential)}
                        disabled={rowBusy}
                        title={t("channelDetail.credentialEdit")}
                        aria-label={t("channelDetail.credentialEditAria", { name: label })}
                      >
                        <Pencil size={16} aria-hidden="true" />
                      </Button>
                      <Button
                        variant="default"
                        size="icon"
                        type="button"
                        onClick={() => moveCredential(credential.id, -1)}
                        disabled={rowBusy || index === 0}
                        title={t("channelDetail.credentialMoveUp")}
                        aria-label={t("channelDetail.credentialMoveUpAria", { name: label })}
                      >
                        {movingUp ? (
                          <LoaderCircle className={PENDING_SPINNER} aria-hidden="true" />
                        ) : (
                          <ArrowUp size={16} aria-hidden="true" />
                        )}
                      </Button>
                      <Button
                        variant="default"
                        size="icon"
                        type="button"
                        onClick={() => moveCredential(credential.id, 1)}
                        disabled={rowBusy || index === extras.length - 1}
                        title={t("channelDetail.credentialMoveDown")}
                        aria-label={t("channelDetail.credentialMoveDownAria", { name: label })}
                      >
                        {movingDown ? (
                          <LoaderCircle className={PENDING_SPINNER} aria-hidden="true" />
                        ) : (
                          <ArrowDown size={16} aria-hidden="true" />
                        )}
                      </Button>
                      <Button
                        variant="default"
                        size="icon"
                        type="button"
                        onClick={() => {
                          void confirmDelete(credential);
                        }}
                        disabled={rowBusy}
                        title={t("channelDetail.credentialDelete")}
                        aria-label={t("channelDetail.credentialDeleteAria", { name: label })}
                      >
                        {deleting ? (
                          <LoaderCircle className={PENDING_SPINNER} aria-hidden="true" />
                        ) : (
                          <Trash2 size={16} aria-hidden="true" />
                        )}
                      </Button>
                    </div>
                  </div>
                  <CredentialRestNote credential={credential} />
                </>
              )}
            </div>
          );
        })}
      </div>

      {extras.length ? null : (
        <EmptyState
          title={t("channelDetail.credentialEmpty")}
          detail={credentials ? t("channelDetail.credentialEmptyDetail") : t("channelDetail.credentialLegacyDetail")}
          compact
        />
      )}

      <form
        className="filter-bar flex flex-wrap items-center gap-2 rounded-lg border border-border-subtle bg-secondary p-3"
        onSubmit={submitAdd}
      >
        <Input
          className="min-w-[160px] flex-1"
          value={nameDraft}
          onChange={(event) => setNameDraft(event.target.value)}
          placeholder={t("channelDetail.credentialNamePlaceholder")}
          aria-label={t("channelDetail.credentialNameLabel")}
          autoComplete="off"
          disabled={addCredential.isPending}
        />
        <Input
          className="min-w-[220px] flex-1"
          type="password"
          value={keyDraft}
          onChange={(event) => setKeyDraft(event.target.value)}
          placeholder={t("channelDetail.credentialKeyPlaceholder")}
          aria-label={t("channelDetail.credentialNewKeyLabel")}
          autoComplete="new-password"
          spellCheck={false}
          disabled={addCredential.isPending}
        />
        <Button variant="primary" type="submit" disabled={addCredential.isPending || !keyDraft.trim()}>
          {addCredential.isPending ? t("channelDetail.credentialAdding") : t("channelDetail.credentialAdd")}
        </Button>
      </form>
    </Panel>
  );
}
