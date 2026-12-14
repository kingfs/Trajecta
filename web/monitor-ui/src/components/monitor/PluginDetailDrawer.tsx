import * as DialogPrimitive from "@radix-ui/react-dialog";
import { Copy, ExternalLink, KeyRound, X } from "lucide-react";
import { toast } from "@/components/ui/sonner";
import { copyText } from "../../lib/clipboard";
import { useI18n } from "../../lib/i18n";
import { localizedDescription, localizedName, orderedEndpoints, planDisplayDescription, planDisplayName } from "../../lib/plugins";
import { InlineTag } from "../patterns/badges";
import { Switch } from "../patterns/switch-control";
import { Button } from "../ui/button";

// One billing plan of a vendor preset: the drawer shows its name, the coding
// flag, the documented key prefix and that plan's own endpoint overrides.
export type PluginPlan = {
  id: string;
  name?: string;
  name_zh?: string;
  description?: string;
  description_zh?: string;
  coding?: boolean;
  key_prefix?: string;
  endpoints?: Record<string, string>;
};

// The facts the drawer renders. `pluginDrawerFacts` (lib/plugins) builds this
// shape from either a plugins-page item or a catalog card; every field is
// optional because the server omits links and plans a vendor does not declare.
export type PluginFacts = {
  id?: string;
  name?: string;
  name_zh?: string;
  region?: string;
  description?: string;
  description_zh?: string;
  docs_url?: string;
  keys_url?: string;
  endpoints?: Record<string, string>;
  protocols?: string[];
  plans?: PluginPlan[];
  models?: { no_list?: boolean };
};

type PluginDetailDrawerProps = {
  facts: PluginFacts | null;
  open: boolean;
  onClose: () => void;
  enabled?: boolean;
  onToggle?: (next: boolean) => void;
  toggleDisabled?: boolean;
};

type EndpointRowProps = {
  protocol: string;
  url: string;
};

// [protocol, url] as orderedEndpoints projects it. lib/plugins is still
// JavaScript, so the pair is pinned here instead of arriving as any[].
type EndpointPair = [protocol: string, url: string];

/*
 * The drawer's chrome and its content rhythm, written as utilities so the
 * drawer keeps its frame once the legacy sheet is gone. The legacy tokens
 * (`plugin-drawer`, `plugin-drawer-head`, `plugin-endpoint-row`, ...) stay on
 * their elements: they are the Playwright hooks, and the detection-plugin
 * drawer reuses the same chrome.
 */
const BACKDROP =
  "nav-modal-backdrop plugin-drawer-backdrop fixed inset-0 z-(--z-overlay) bg-[color:var(--scrim)] backdrop-blur-[3px] data-[state=closed]:animate-trajecta-overlay-out data-[state=open]:animate-trajecta-overlay-in motion-reduce:animate-none";
const DRAWER =
  "plugin-drawer fixed inset-y-0 right-0 z-(--z-modal) flex h-[100dvh] w-[min(460px,94vw)] flex-col border-l border-border bg-card text-foreground shadow-[var(--shadow-lg)] outline-none data-[state=closed]:animate-trajecta-content-out data-[state=open]:animate-trajecta-content-in motion-reduce:animate-none";
const HEAD = "plugin-drawer-head flex items-start justify-between gap-3 border-b border-border-subtle px-5 py-4";
const HEAD_NAME = "plugin-drawer-head-name min-w-0";
const EYEBROW = "eyebrow m-0 text-label font-semibold tracking-[0.08em] uppercase text-faint";
const TITLE =
  "plugin-drawer-title mt-0.5 flex flex-wrap items-center gap-2 text-base font-semibold tracking-[-0.01em] text-foreground wrap-anywhere";
const HEAD_ACTIONS = "plugin-drawer-head-actions flex shrink-0 items-center gap-2.5";
const BODY = "plugin-drawer-body grid flex-1 content-start gap-4 overflow-y-auto px-5 pt-4 pb-6 [scrollbar-width:thin]";
const DESC = "plugin-drawer-desc m-0 text-xs leading-relaxed text-muted-foreground";
const LINKS = "plugin-drawer-links flex flex-wrap gap-2.5";
const LINK =
  "plugin-link-btn inline-flex items-center gap-1.5 rounded-md border border-border bg-secondary px-3 py-1.5 text-xs font-medium text-foreground no-underline transition-colors hover:border-brand-border hover:text-brand";
const SECTION = "plugin-drawer-section grid gap-2";
const SECTION_HINT = "trace-subline m-0 text-xs leading-relaxed text-muted-foreground";
const ENDPOINT_LIST = "plugin-endpoint-list grid gap-1.5";
const ENDPOINT_ROW =
  "plugin-endpoint-row grid grid-cols-[minmax(96px,auto)_minmax(0,1fr)_auto] items-center gap-2 rounded-md border border-border-subtle bg-secondary px-2.5 py-1.5";
const ENDPOINT_PROTOCOL = "plugin-endpoint-protocol text-label font-semibold tracking-[0.08em] uppercase text-faint whitespace-nowrap";
const ENDPOINT_URL = "plugin-endpoint-url truncate font-mono text-xs text-muted-foreground";
const COPY =
  "plugin-copy inline-flex size-[22px] items-center justify-center rounded-(--radius-sm) border-0 bg-transparent text-faint transition-colors hover:bg-card hover:text-brand";
const PLAN_LIST = "plugin-plan-list grid gap-2.5";
const PLAN_CARD = "plugin-plan-card grid gap-2 rounded-xl border border-border-subtle bg-secondary p-3";
const PLAN_HEAD = "plugin-plan-head flex flex-wrap items-center gap-2";
const PLAN_NAME = "text-sm font-semibold text-foreground";
const KEY_PREFIX = "plugin-key-prefix rounded-(--radius-sm) bg-card px-1.5 py-px font-mono text-label text-muted-foreground";
const PLAN_DESC = "trace-subline m-0 text-xs leading-relaxed text-muted-foreground";

const PROTOCOL_LABEL_KEYS: Record<string, string> = {
  chat_completions: "providers.interfaceChat",
  responses: "providers.interfaceResponses",
  messages: "providers.interfaceMessages",
  gemini: "providers.interfaceGemini",
};

function endpointPairs(endpoints: Record<string, string> | undefined): EndpointPair[] {
  return orderedEndpoints(endpoints) as EndpointPair[];
}

function EndpointRow({ protocol, url }: EndpointRowProps) {
  const { t } = useI18n();
  const copy = async () => {
    if (await copyText(url)) {
      toast.success(t("common.copied"));
    }
  };
  return (
    <div className={ENDPOINT_ROW}>
      <span className={ENDPOINT_PROTOCOL}>{t(PROTOCOL_LABEL_KEYS[protocol] || protocol)}</span>
      <code className={ENDPOINT_URL} title={url}>
        {url}
      </code>
      <button type="button" className={COPY} onClick={copy} aria-label={t("common.copy")} title={t("common.copy")}>
        <Copy size={12} aria-hidden="true" />
      </button>
    </div>
  );
}

// PluginDetailDrawer is the right-side sheet behind a plugin card (and the link
// icon in the channel creation dialog). It answers "what does this vendor
// offer": description, docs/key links, the per-protocol API bases and every
// plan's endpoints. It is informational; the enable switch is optional so the
// creation dialog can open it read-only without losing the form behind it.
export function PluginDetailDrawer({ facts, open, onClose, enabled = false, onToggle, toggleDisabled = false }: PluginDetailDrawerProps) {
  const { t, language } = useI18n();
  if (!facts) return null;
  const defaultEndpoints = endpointPairs(facts.endpoints);
  const plans = facts.plans ?? [];
  return (
    <DialogPrimitive.Root open={open} onOpenChange={(next) => (next ? undefined : onClose())}>
      <DialogPrimitive.Portal>
        <DialogPrimitive.Overlay className={BACKDROP} />
        <DialogPrimitive.Content className={DRAWER} aria-describedby={undefined}>
          <header className={HEAD}>
            <div className={HEAD_NAME}>
              <p className={EYEBROW}>{t("plugins.tabChannels")}</p>
              <DialogPrimitive.Title className={TITLE}>
                {localizedName(facts, language)}
                {facts.region ? <InlineTag tone="default">{t(`plugins.region.${facts.region}`)}</InlineTag> : null}
              </DialogPrimitive.Title>
            </div>
            <div className={HEAD_ACTIONS}>
              {onToggle ? (
                <Switch checked={Boolean(enabled)} disabled={toggleDisabled} onChange={onToggle} label={t("plugins.enableSwitch")} />
              ) : null}
              <DialogPrimitive.Close asChild>
                <Button variant="default" size="icon" type="button" aria-label={t("common.close")}>
                  <X size={14} aria-hidden="true" />
                </Button>
              </DialogPrimitive.Close>
            </div>
          </header>
          <div className={BODY}>
            {localizedDescription(facts, language) ? <p className={DESC}>{localizedDescription(facts, language)}</p> : null}
            <div className={LINKS}>
              {facts.docs_url ? (
                <a className={LINK} href={facts.docs_url} target="_blank" rel="noreferrer">
                  <ExternalLink size={13} aria-hidden="true" />
                  <span>{t("plugins.docs")}</span>
                </a>
              ) : null}
              {facts.keys_url ? (
                <a className={LINK} href={facts.keys_url} target="_blank" rel="noreferrer">
                  <KeyRound size={13} aria-hidden="true" />
                  <span>{t("plugins.keys")}</span>
                </a>
              ) : null}
            </div>

            <section className={SECTION}>
              <h3 className="m-0 text-sm font-semibold tracking-normal text-foreground normal-case">{t("plugins.interfaces")}</h3>
              <p className={`${SECTION_HINT} plugin-drawer-section-hint`}>{t("plugins.defaultEndpoints")}</p>
              <div className={ENDPOINT_LIST}>
                {defaultEndpoints.map(([protocol, url]) => (
                  <EndpointRow key={protocol} protocol={protocol} url={url} />
                ))}
              </div>
              {facts.models?.no_list ? <p className={`${SECTION_HINT} plugin-drawer-note`}>{t("providers.noModelListHint")}</p> : null}
            </section>

            {plans.length ? (
              <section className={SECTION}>
                <h3 className="m-0 text-sm font-semibold tracking-normal text-foreground normal-case">{t("plugins.plans")}</h3>
                <div className={PLAN_LIST}>
                  {plans.map((plan) => (
                    <div className={PLAN_CARD} key={plan.id}>
                      <div className={PLAN_HEAD}>
                        <strong className={PLAN_NAME}>{planDisplayName(plan, language)}</strong>
                        {plan.coding ? <InlineTag tone="accent">{t("providers.codingPlan")}</InlineTag> : null}
                        {plan.key_prefix ? (
                          <code className={KEY_PREFIX} title={plan.key_prefix}>
                            {plan.key_prefix}…
                          </code>
                        ) : null}
                      </div>
                      {planDisplayDescription(plan, language) ? (
                        <p className={`${PLAN_DESC} plugin-plan-desc`}>{planDisplayDescription(plan, language)}</p>
                      ) : null}
                      <div className={ENDPOINT_LIST}>
                        {endpointPairs(plan.endpoints).map(([protocol, url]) => (
                          <EndpointRow key={protocol} protocol={protocol} url={url} />
                        ))}
                      </div>
                    </div>
                  ))}
                </div>
              </section>
            ) : null}
          </div>
        </DialogPrimitive.Content>
      </DialogPrimitive.Portal>
    </DialogPrimitive.Root>
  );
}
