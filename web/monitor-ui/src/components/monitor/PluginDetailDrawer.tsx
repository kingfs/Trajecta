import * as DialogPrimitive from "@radix-ui/react-dialog";
import { Copy, ExternalLink, KeyRound, X } from "lucide-react";
import { toast } from "sonner";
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
    <div className="plugin-endpoint-row">
      <span className="plugin-endpoint-protocol">{t(PROTOCOL_LABEL_KEYS[protocol] || protocol)}</span>
      <code className="plugin-endpoint-url" title={url}>
        {url}
      </code>
      <button type="button" className="plugin-copy" onClick={copy} aria-label={t("common.copy")} title={t("common.copy")}>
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
        <DialogPrimitive.Overlay className="nav-modal-backdrop plugin-drawer-backdrop" />
        <DialogPrimitive.Content className="plugin-drawer" aria-describedby={undefined}>
          <header className="plugin-drawer-head">
            <div className="plugin-drawer-head-name">
              <p className="eyebrow">{t("plugins.tabChannels")}</p>
              <DialogPrimitive.Title className="plugin-drawer-title">
                {localizedName(facts, language)}
                {facts.region ? <InlineTag tone="default">{t(`plugins.region.${facts.region}`)}</InlineTag> : null}
              </DialogPrimitive.Title>
            </div>
            <div className="plugin-drawer-head-actions">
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
          <div className="plugin-drawer-body">
            {localizedDescription(facts, language) ? <p className="plugin-drawer-desc">{localizedDescription(facts, language)}</p> : null}
            <div className="plugin-drawer-links">
              {facts.docs_url ? (
                <a className="plugin-link-btn" href={facts.docs_url} target="_blank" rel="noreferrer">
                  <ExternalLink size={13} aria-hidden="true" />
                  <span>{t("plugins.docs")}</span>
                </a>
              ) : null}
              {facts.keys_url ? (
                <a className="plugin-link-btn" href={facts.keys_url} target="_blank" rel="noreferrer">
                  <KeyRound size={13} aria-hidden="true" />
                  <span>{t("plugins.keys")}</span>
                </a>
              ) : null}
            </div>

            <section className="plugin-drawer-section">
              <h3>{t("plugins.interfaces")}</h3>
              <p className="trace-subline plugin-drawer-section-hint">{t("plugins.defaultEndpoints")}</p>
              <div className="plugin-endpoint-list">
                {defaultEndpoints.map(([protocol, url]) => (
                  <EndpointRow key={protocol} protocol={protocol} url={url} />
                ))}
              </div>
              {facts.models?.no_list ? <p className="trace-subline plugin-drawer-note">{t("providers.noModelListHint")}</p> : null}
            </section>

            {plans.length ? (
              <section className="plugin-drawer-section">
                <h3>{t("plugins.plans")}</h3>
                <div className="plugin-plan-list">
                  {plans.map((plan) => (
                    <div className="plugin-plan-card" key={plan.id}>
                      <div className="plugin-plan-head">
                        <strong>{planDisplayName(plan, language)}</strong>
                        {plan.coding ? <InlineTag tone="accent">{t("providers.codingPlan")}</InlineTag> : null}
                        {plan.key_prefix ? (
                          <code className="plugin-key-prefix" title={plan.key_prefix}>
                            {plan.key_prefix}…
                          </code>
                        ) : null}
                      </div>
                      {planDisplayDescription(plan, language) ? (
                        <p className="trace-subline plugin-plan-desc">{planDisplayDescription(plan, language)}</p>
                      ) : null}
                      <div className="plugin-endpoint-list">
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
