import React from "react";
import { Copy, ExternalLink, KeyRound, X } from "lucide-react";
import { toast } from "sonner";
import { Button } from "../ui/button";
import { Badge } from "../ui/badge";
import { Sheet, SheetContent, SheetSection, SheetSectionTitle } from "../ui/sheet";
import { Switch } from "../common/Controls";
import { useI18n } from "../../lib/i18n";
import { copyText } from "../../lib/clipboard";
import {
  localizedName,
  localizedDescription,
  planDisplayName,
  planDisplayDescription,
  orderedEndpoints,
} from "../../lib/plugins";

const PROTOCOL_LABEL_KEYS = {
  chat_completions: "providers.interfaceChat",
  responses: "providers.interfaceResponses",
  messages: "providers.interfaceMessages",
  gemini: "providers.interfaceGemini",
};

const CODE_BOX = "min-w-0 flex-1 truncate font-mono text-xs text-foreground";

function EndpointRow({ protocol, url }) {
  const { t } = useI18n();
  const copy = async () => {
    if (await copyText(url)) {
      toast.success(t("common.copied"));
    }
  };
  return (
    <div className="flex min-w-0 items-center gap-2 rounded-md border border-border-subtle bg-[var(--surface-inset)] px-2 py-1.5">
      <span className="w-24 shrink-0 text-xs text-muted-foreground">{t(PROTOCOL_LABEL_KEYS[protocol] || protocol)}</span>
      <code className={CODE_BOX} title={url}>{url}</code>
      <Button variant="default" size="icon-sm" type="button" onClick={copy} aria-label={t("common.copy")} title={t("common.copy")}>
        <Copy size={12} aria-hidden="true" />
      </Button>
    </div>
  );
}

// PluginDetailDrawer is the right-side sheet behind a plugin card (and the link
// icon in the channel creation dialog). It answers "what does this vendor
// offer": description, docs/key links, the per-protocol API bases and every
// plan's endpoints. It is informational; the enable switch is optional so the
// creation dialog can open it read-only without losing the form behind it.
//
// The props are the public contract two other lanes rely on - the channels page
// opens it from the catalog with only `facts`/`open`/`onClose` - so the switch
// stays optional and the sheet stays a controlled drawer.
export function PluginDetailDrawer({ facts, open, onClose, enabled = false, onToggle, toggleDisabled = false }) {
  const { t, language } = useI18n();
  if (!facts) return null;
  const defaultEndpoints = orderedEndpoints(facts.endpoints);
  return (
    <Sheet open={open} onOpenChange={(next) => (next ? undefined : onClose())}>
      <SheetContent title={localizedName(facts, language)} hideTitle closeLabel={t("common.close")}>
        <header className="sticky top-0 z-10 flex shrink-0 items-start justify-between gap-3 border-b border-border-subtle bg-card px-4 py-3">
          <div className="min-w-0">
            <p className="text-label font-semibold tracking-[0.08em] text-faint uppercase">{t("plugins.tabChannels")}</p>
            <div className="flex min-w-0 items-center gap-2">
              <h2 className="min-w-0 truncate text-base font-semibold text-foreground">{localizedName(facts, language)}</h2>
              {facts.region ? <Badge>{t(`plugins.region.${facts.region}`)}</Badge> : null}
            </div>
          </div>
          <div className="flex shrink-0 items-center gap-2">
            {onToggle ? (
              <Switch checked={Boolean(enabled)} disabled={toggleDisabled} onChange={onToggle} label={t("plugins.enableSwitch")} />
            ) : null}
            <Button variant="default" size="icon" type="button" aria-label={t("common.close")} onClick={onClose}>
              <X size={14} aria-hidden="true" />
            </Button>
          </div>
        </header>

        <SheetSection>
          {localizedDescription(facts, language) ? (
            <p className="m-0 text-sm leading-relaxed text-muted-foreground">{localizedDescription(facts, language)}</p>
          ) : null}
          <div className="mt-3 flex flex-wrap items-center gap-2">
            {facts.docs_url ? (
              <Button asChild variant="ghost" size="sm">
                <a href={facts.docs_url} target="_blank" rel="noreferrer">
                  <ExternalLink size={13} aria-hidden="true" />
                  <span>{t("plugins.docs")}</span>
                </a>
              </Button>
            ) : null}
            {facts.keys_url ? (
              <Button asChild variant="ghost" size="sm">
                <a href={facts.keys_url} target="_blank" rel="noreferrer">
                  <KeyRound size={13} aria-hidden="true" />
                  <span>{t("plugins.keys")}</span>
                </a>
              </Button>
            ) : null}
          </div>
        </SheetSection>

        <SheetSection>
          <SheetSectionTitle>{t("plugins.interfaces")}</SheetSectionTitle>
          <p className="m-0 mb-2 text-xs text-muted-foreground">{t("plugins.defaultEndpoints")}</p>
          <div className="flex flex-col gap-1.5">
            {defaultEndpoints.map(([protocol, url]) => (
              <EndpointRow key={protocol} protocol={protocol} url={url} />
            ))}
          </div>
          {facts.models?.no_list ? <p className="m-0 mt-2 text-xs text-muted-foreground">{t("providers.noModelListHint")}</p> : null}
        </SheetSection>

        {facts.plans?.length ? (
          <SheetSection>
            <SheetSectionTitle>{t("plugins.plans")}</SheetSectionTitle>
            <div className="flex flex-col gap-3">
              {facts.plans.map((plan) => (
                <div className="flex flex-col gap-2 rounded-md border border-border-subtle p-3" key={plan.id}>
                  <div className="flex flex-wrap items-center gap-2">
                    <strong className="text-sm font-semibold text-foreground">{planDisplayName(plan, language)}</strong>
                    {plan.coding ? <Badge tone="accent">{t("providers.codingPlan")}</Badge> : null}
                    {plan.key_prefix ? <code className="font-mono text-xs text-faint" title={plan.key_prefix}>{plan.key_prefix}…</code> : null}
                  </div>
                  {planDisplayDescription(plan, language) ? (
                    <p className="m-0 text-xs leading-relaxed text-muted-foreground">{planDisplayDescription(plan, language)}</p>
                  ) : null}
                  <div className="flex flex-col gap-1.5">
                    {orderedEndpoints(plan.endpoints).map(([protocol, url]) => (
                      <EndpointRow key={protocol} protocol={protocol} url={url} />
                    ))}
                  </div>
                </div>
              ))}
            </div>
          </SheetSection>
        ) : null}
      </SheetContent>
    </Sheet>
  );
}
