import React from "react";
import * as DialogPrimitive from "@radix-ui/react-dialog";
import { X } from "lucide-react";
import { Button } from "../ui/button";
import { InlineTag } from "../common/Badges";
import { Switch } from "../common/Controls";
import { useI18n } from "../../lib/i18n";
import {
  localizedName,
  localizedDescription,
  orderedDetectorLanes,
  detectorPIIEnabled,
} from "../../lib/plugins";

// The only plugin with a settings surface today: its opaque settings carry the
// rule-level switches (disable_pii, disabled_rules) of the compiled DFA.
const SECRETMASK_ID = "secretmask";

// DetectorPluginDrawer is the right-side sheet behind a detection-plugin card.
// It answers "what does this algorithm do and where does it run": description,
// contract/lanes facts, the rule catalog and — for secretmask — the personal
// data switch. It shares the channel drawer's chrome; the enable switch is
// optional so a read-only caller can open it without write handlers.
export function DetectorPluginDrawer({
  item,
  open,
  onClose,
  enabled = false,
  onToggle,
  toggleDisabled = false,
  onPIIToggle,
  piiToggleDisabled = false,
}) {
  const { t, language } = useI18n();
  if (!item) return null;
  const rules = Array.isArray(item.rules) ? item.rules : [];
  return (
    <DialogPrimitive.Root open={open} onOpenChange={(next) => (next ? undefined : onClose())}>
      <DialogPrimitive.Portal>
        <DialogPrimitive.Overlay className="nav-modal-backdrop plugin-drawer-backdrop bg-black/50 backdrop-blur-[2px]" />
        <DialogPrimitive.Content className="plugin-drawer border-l border-border-subtle bg-card shadow-lg" aria-describedby={undefined}>
          <header className="plugin-drawer-head sticky top-0 z-10 border-b border-border-subtle bg-card/95 px-5 py-4 backdrop-blur">
            <div className="plugin-drawer-head-name">
              <p className="eyebrow">{t("plugins.tabDetection")}</p>
              <DialogPrimitive.Title className="plugin-drawer-title">
                {localizedName(item, language)}
                {item.kind ? <InlineTag tone="accent">{t(`plugins.kind.${item.kind}`)}</InlineTag> : null}
              </DialogPrimitive.Title>
            </div>
            <div className="plugin-drawer-head-actions">
              {item.always_on ? (
                <InlineTag tone="green">{t("plugins.detectionAlwaysOn")}</InlineTag>
              ) : onToggle ? (
                <Switch checked={Boolean(enabled)} disabled={toggleDisabled} onChange={onToggle} label={t("plugins.enableSwitch")} />
              ) : null}
              <DialogPrimitive.Close asChild>
                <Button variant="default" size="icon" type="button" aria-label={t("common.close")}>
                  <X size={14} aria-hidden="true" />
                </Button>
              </DialogPrimitive.Close>
            </div>
          </header>
          <div className="plugin-drawer-body space-y-6 px-5 py-4">
            {localizedDescription(item, language) ? (
              <p className="plugin-drawer-desc text-sm leading-relaxed text-secondary">{localizedDescription(item, language)}</p>
            ) : null}
            {item.always_on ? (
              <p className="plugin-drawer-note detector-always-on-note">{t("plugins.detectionAlwaysOnHint")}</p>
            ) : null}

            <section className="plugin-drawer-section">
              <h3 className="mb-2 text-xs font-semibold uppercase tracking-wide text-faint">{t("plugins.detectionRuntime")}</h3>
              <div className="detector-facts divide-y divide-border-subtle rounded-md border border-border-subtle font-mono text-xs">
                <div className="detector-fact-row flex h-8 items-center justify-between px-3">
                  <span className="detector-fact-label text-faint">{t("plugins.detectionContract")}</span>
                  <InlineTag tone="default">{t(`plugins.contract.${item.contract}`)}</InlineTag>
                </div>
                <div className="detector-fact-row flex min-h-8 items-center justify-between px-3 py-1">
                  <span className="detector-fact-label text-faint">{t("plugins.detectionLanes")}</span>
                  <span className="detector-plugin-tags">
                    {orderedDetectorLanes(item.lanes).map((lane) => (
                      <InlineTag key={lane} tone={lane === "hot" ? "gold" : "default"}>{t(`plugins.lane.${lane}`)}</InlineTag>
                    ))}
                  </span>
                </div>
                {item.builtin ? (
                  <div className="detector-fact-row">
                    <span className="detector-fact-label">{t("plugins.detectionOrigin")}</span>
                    <InlineTag tone="green">{t("plugins.detectionBuiltin")}</InlineTag>
                  </div>
                ) : null}
                {item.always_on ? (
                  <div className="detector-fact-row">
                    <span className="detector-fact-label">{t("plugins.detectionAvailability")}</span>
                    <InlineTag tone="green">{t("plugins.detectionAlwaysOn")}</InlineTag>
                  </div>
                ) : null}
              </div>
            </section>

            <section className="plugin-drawer-section">
              <h3 className="mb-2 text-xs font-semibold uppercase tracking-wide text-faint">{t("plugins.detectionPoints")}</h3>
              <p className="trace-subline plugin-drawer-section-hint mb-2">{t("plugins.detectionPointsHint")}</p>
              {Array.isArray(item.points) && item.points.length ? (
                <div className="detector-point-list flex flex-wrap gap-1.5">
                  {item.points.map((point) => (
                    <code className="detector-point rounded-full border border-brand-border bg-brand-soft px-2 py-0.5 font-mono text-[11px] text-brand-strong" key={point} title={point}>{point}</code>
                  ))}
                </div>
              ) : (
                <p className="trace-subline plugin-drawer-note">{t("plugins.detectionNoPoints")}</p>
              )}
            </section>

            {item.id === SECRETMASK_ID ? (
              <section className="plugin-drawer-section">
                <h3 className="mb-2 text-xs font-semibold uppercase tracking-wide text-faint">{t("plugins.detectionSettings")}</h3>
                <div className="detector-setting-row flex items-center justify-between gap-3 rounded-md border border-border-subtle bg-surface-2 px-3 py-2.5">
                  <div className="detector-setting-text">
                    <strong>{t("plugins.detectionPiiToggle")}</strong>
                    <p className="trace-subline">{t("plugins.detectionPiiHint")}</p>
                  </div>
                  {onPIIToggle ? (
                    <Switch
                      checked={detectorPIIEnabled(item)}
                      disabled={piiToggleDisabled}
                      onChange={onPIIToggle}
                      label={t("plugins.detectionPiiToggle")}
                    />
                  ) : null}
                </div>
              </section>
            ) : null}

            <section className="plugin-drawer-section">
              <h3 className="mb-2 text-xs font-semibold uppercase tracking-wide text-faint">{t("plugins.detectionRules")}</h3>
              {rules.length ? (
                <>
                  <p className="trace-subline plugin-drawer-section-hint font-mono tabular-nums">{t("plugins.detectionRulesCount", { count: rules.length })}</p>
                  <div className="detector-rule-list mt-2 divide-y divide-border-subtle rounded-md border border-border-subtle font-mono text-xs">
                    {rules.map((rule) => (
                      <div className="detector-rule-row flex h-8 items-center justify-between gap-2 px-3 transition-colors hover:bg-surface-hover" key={rule.name}>
                        <code className="detector-rule-name truncate" title={rule.name}>{rule.name}</code>
                        <span className="detector-rule-meta">
                          {rule.kind ? <InlineTag tone="default">{rule.kind}</InlineTag> : null}
                          {rule.vendor ? <span className="detector-rule-vendor">{rule.vendor}</span> : null}
                          {rule.report_only ? <InlineTag tone="gold">{t("plugins.detectionReportOnly")}</InlineTag> : null}
                        </span>
                      </div>
                    ))}
                  </div>
                </>
              ) : (
                <p className="trace-subline plugin-drawer-note">{t("plugins.detectionNoRules")}</p>
              )}
            </section>
          </div>
        </DialogPrimitive.Content>
      </DialogPrimitive.Portal>
    </DialogPrimitive.Root>
  );
}
