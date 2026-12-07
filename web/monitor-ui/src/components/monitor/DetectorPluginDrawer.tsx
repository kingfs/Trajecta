import * as DialogPrimitive from "@radix-ui/react-dialog";
import { X } from "lucide-react";
import { useI18n } from "../../lib/i18n";
import { detectorPIIEnabled, localizedDescription, localizedName, orderedDetectorLanes } from "../../lib/plugins";
import { InlineTag } from "../patterns/badges";
import { Switch } from "../patterns/switch-control";
import { Button } from "../ui/button";

// One rule of a detection plugin's compiled catalog. `report_only` rules are
// never rewritten, which is why the drawer tags them instead of a switch.
export type DetectorRule = {
  name: string;
  kind?: string;
  vendor?: string;
  report_only?: boolean;
};

// The plugin facts the drawer renders. The list endpoint's items carry the
// catalog fields (kind/contract/lanes) and the secretmask-only settings object;
// every optional field is one the server may omit for a given plugin.
export type DetectorPluginItem = {
  id: string;
  name?: string;
  name_zh?: string;
  kind?: string;
  contract?: string;
  lanes?: string[];
  builtin?: boolean;
  always_on?: boolean;
  points?: string[];
  rules?: DetectorRule[];
  settings?: Record<string, unknown>;
};

type DetectorPluginDrawerProps = {
  item: DetectorPluginItem | null;
  open: boolean;
  onClose: () => void;
  enabled?: boolean;
  onToggle?: (next: boolean) => void;
  toggleDisabled?: boolean;
  onPIIToggle?: (next: boolean) => void;
  piiToggleDisabled?: boolean;
};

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
}: DetectorPluginDrawerProps) {
  const { t, language } = useI18n();
  if (!item) return null;
  const rules: DetectorRule[] = Array.isArray(item.rules) ? item.rules : [];
  const lanes: string[] = orderedDetectorLanes(item.lanes);
  const points: string[] = Array.isArray(item.points) ? item.points : [];
  return (
    <DialogPrimitive.Root open={open} onOpenChange={(next) => (next ? undefined : onClose())}>
      <DialogPrimitive.Portal>
        <DialogPrimitive.Overlay className="nav-modal-backdrop plugin-drawer-backdrop" />
        <DialogPrimitive.Content className="plugin-drawer" aria-describedby={undefined}>
          <header className="plugin-drawer-head">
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
          <div className="plugin-drawer-body">
            {localizedDescription(item, language) ? <p className="plugin-drawer-desc">{localizedDescription(item, language)}</p> : null}
            {item.always_on ? <p className="plugin-drawer-note detector-always-on-note">{t("plugins.detectionAlwaysOnHint")}</p> : null}

            <section className="plugin-drawer-section">
              <h3>{t("plugins.detectionRuntime")}</h3>
              <div className="detector-facts">
                <div className="detector-fact-row">
                  <span className="detector-fact-label">{t("plugins.detectionContract")}</span>
                  <InlineTag tone="default">{t(`plugins.contract.${item.contract}`)}</InlineTag>
                </div>
                <div className="detector-fact-row">
                  <span className="detector-fact-label">{t("plugins.detectionLanes")}</span>
                  <span className="detector-plugin-tags">
                    {lanes.map((lane) => (
                      <InlineTag key={lane} tone={lane === "hot" ? "gold" : "default"}>
                        {t(`plugins.lane.${lane}`)}
                      </InlineTag>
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
              <h3>{t("plugins.detectionPoints")}</h3>
              <p className="trace-subline plugin-drawer-section-hint">{t("plugins.detectionPointsHint")}</p>
              {points.length ? (
                <div className="detector-point-list">
                  {points.map((point) => (
                    <code className="detector-point" key={point} title={point}>
                      {point}
                    </code>
                  ))}
                </div>
              ) : (
                <p className="trace-subline plugin-drawer-note">{t("plugins.detectionNoPoints")}</p>
              )}
            </section>

            {item.id === SECRETMASK_ID ? (
              <section className="plugin-drawer-section">
                <h3>{t("plugins.detectionSettings")}</h3>
                <div className="detector-setting-row">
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
              <h3>{t("plugins.detectionRules")}</h3>
              {rules.length ? (
                <>
                  <p className="trace-subline plugin-drawer-section-hint">{t("plugins.detectionRulesCount", { count: rules.length })}</p>
                  <div className="detector-rule-list">
                    {rules.map((rule) => (
                      <div className="detector-rule-row" key={rule.name}>
                        <code className="detector-rule-name" title={rule.name}>
                          {rule.name}
                        </code>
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
