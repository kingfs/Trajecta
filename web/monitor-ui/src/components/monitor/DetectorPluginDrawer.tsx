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

/*
 * The right-side sheet, written against the primitives instead of the legacy
 * sheet: the overlay is a scrim, the sheet owns its own scroll region, and the
 * body is one column of sections so a long rule catalog scrolls without moving
 * the header. The fact rows and the rule rows share the inset surface the
 * console uses for a labelled value on a card.
 */
const BACKDROP = "nav-modal-backdrop plugin-drawer-backdrop fixed inset-0 z-(--z-overlay) bg-[var(--scrim)] backdrop-blur-[3px]";
const DRAWER =
  "plugin-drawer fixed inset-y-0 right-0 z-(--z-modal) flex w-[min(94vw,28rem)] flex-col border-l border-border bg-card shadow-[var(--shadow-lg)] outline-none";
const HEAD = "plugin-drawer-head flex items-start justify-between gap-3 border-b border-border-subtle px-5 py-3.5";
const HEAD_ACTIONS = "plugin-drawer-head-actions flex flex-none items-center gap-2.5";
const TITLE = "plugin-drawer-title mt-0.5 flex flex-wrap items-center gap-2 font-sans text-base font-semibold break-words text-foreground";
const EYEBROW = "eyebrow m-0 mb-0.5 text-label font-semibold tracking-[0.08em] uppercase text-faint";
const BODY = "plugin-drawer-body grid min-h-0 flex-1 content-start gap-4.5 overflow-y-auto px-5 pt-4 pb-6";
const DESC = "plugin-drawer-desc m-0 text-xs leading-relaxed text-muted-foreground";
const NOTE = "trace-subline plugin-drawer-note m-0 text-xs leading-relaxed text-muted-foreground";
const PII_HINT = "trace-subline m-0 text-xs leading-relaxed text-muted-foreground";
const ALWAYS_ON_NOTE =
  "plugin-drawer-note detector-always-on-note m-0 rounded-md border border-success-border bg-success-soft px-2.5 py-2 text-xs leading-relaxed text-muted-foreground";
const SECTION = "plugin-drawer-section grid gap-2";
const SECTION_HINT = "trace-subline plugin-drawer-section-hint m-0 text-xs leading-relaxed text-muted-foreground";
const FACTS = "detector-facts grid gap-1.5";
const FACT_ROW =
  "detector-fact-row flex flex-wrap items-center justify-between gap-2.5 rounded-md border border-border-subtle bg-input px-2.5 py-[7px]";
const FACT_LABEL = "detector-fact-label text-label font-semibold tracking-[0.08em] uppercase whitespace-nowrap text-faint";
const TAGS = "detector-plugin-tags flex min-w-0 flex-wrap items-center gap-1.5";
const POINTS = "detector-point-list flex flex-wrap gap-1.5";
const POINT =
  "detector-point mono rounded-md border border-border-subtle bg-input px-2 py-[3px] font-mono text-label whitespace-nowrap text-muted-foreground";
const SETTING_ROW =
  "detector-setting-row flex flex-wrap items-start justify-between gap-3 rounded-md border border-border-subtle bg-input px-3 py-2.5";
const SETTING_TEXT = "detector-setting-text grid min-w-0 gap-1";
const SETTING_TITLE = "text-sm font-semibold text-foreground";
const RULES = "detector-rule-list grid gap-1.5";
const RULE_ROW =
  "detector-rule-row flex flex-wrap items-center justify-between gap-2 rounded-md border border-border-subtle bg-input px-2.5 py-[7px]";
const RULE_NAME = "detector-rule-name mono min-w-0 truncate font-mono text-label";
const RULE_META = "detector-rule-meta flex flex-none flex-wrap items-center justify-end gap-1.5";
const RULE_VENDOR = "detector-rule-vendor text-label whitespace-nowrap text-faint";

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
        <DialogPrimitive.Overlay className={BACKDROP} />
        <DialogPrimitive.Content className={DRAWER} aria-describedby={undefined}>
          <header className={HEAD}>
            <div className="plugin-drawer-head-name min-w-0">
              <p className={EYEBROW}>{t("plugins.tabDetection")}</p>
              <DialogPrimitive.Title className={TITLE}>
                {localizedName(item, language)}
                {item.kind ? <InlineTag tone="accent">{t(`plugins.kind.${item.kind}`)}</InlineTag> : null}
              </DialogPrimitive.Title>
            </div>
            <div className={HEAD_ACTIONS}>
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
          <div className={BODY}>
            {localizedDescription(item, language) ? <p className={DESC}>{localizedDescription(item, language)}</p> : null}
            {item.always_on ? <p className={ALWAYS_ON_NOTE}>{t("plugins.detectionAlwaysOnHint")}</p> : null}

            <section className={SECTION}>
              <h3 className="m-0 text-sm font-semibold text-foreground">{t("plugins.detectionRuntime")}</h3>
              <div className={FACTS}>
                <div className={FACT_ROW}>
                  <span className={FACT_LABEL}>{t("plugins.detectionContract")}</span>
                  <InlineTag tone="default">{t(`plugins.contract.${item.contract}`)}</InlineTag>
                </div>
                <div className={FACT_ROW}>
                  <span className={FACT_LABEL}>{t("plugins.detectionLanes")}</span>
                  <span className={TAGS}>
                    {lanes.map((lane) => (
                      <InlineTag key={lane} tone={lane === "hot" ? "gold" : "default"}>
                        {t(`plugins.lane.${lane}`)}
                      </InlineTag>
                    ))}
                  </span>
                </div>
                {item.builtin ? (
                  <div className={FACT_ROW}>
                    <span className={FACT_LABEL}>{t("plugins.detectionOrigin")}</span>
                    <InlineTag tone="green">{t("plugins.detectionBuiltin")}</InlineTag>
                  </div>
                ) : null}
                {item.always_on ? (
                  <div className={FACT_ROW}>
                    <span className={FACT_LABEL}>{t("plugins.detectionAvailability")}</span>
                    <InlineTag tone="green">{t("plugins.detectionAlwaysOn")}</InlineTag>
                  </div>
                ) : null}
              </div>
            </section>

            <section className={SECTION}>
              <h3 className="m-0 text-sm font-semibold text-foreground">{t("plugins.detectionPoints")}</h3>
              <p className={SECTION_HINT}>{t("plugins.detectionPointsHint")}</p>
              {points.length ? (
                <div className={POINTS}>
                  {points.map((point) => (
                    <code className={POINT} key={point} title={point}>
                      {point}
                    </code>
                  ))}
                </div>
              ) : (
                <p className={NOTE}>{t("plugins.detectionNoPoints")}</p>
              )}
            </section>

            {item.id === SECRETMASK_ID ? (
              <section className={SECTION}>
                <h3 className="m-0 text-sm font-semibold text-foreground">{t("plugins.detectionSettings")}</h3>
                <div className={SETTING_ROW}>
                  <div className={SETTING_TEXT}>
                    <strong className={SETTING_TITLE}>{t("plugins.detectionPiiToggle")}</strong>
                    <p className={PII_HINT}>{t("plugins.detectionPiiHint")}</p>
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

            <section className={SECTION}>
              <h3 className="m-0 text-sm font-semibold text-foreground">{t("plugins.detectionRules")}</h3>
              {rules.length ? (
                <>
                  <p className={SECTION_HINT}>{t("plugins.detectionRulesCount", { count: rules.length })}</p>
                  <div className={RULES}>
                    {rules.map((rule) => (
                      <div className={RULE_ROW} key={rule.name}>
                        <code className={RULE_NAME} title={rule.name}>
                          {rule.name}
                        </code>
                        <span className={RULE_META}>
                          {rule.kind ? <InlineTag tone="default">{rule.kind}</InlineTag> : null}
                          {rule.vendor ? <span className={RULE_VENDOR}>{rule.vendor}</span> : null}
                          {rule.report_only ? <InlineTag tone="gold">{t("plugins.detectionReportOnly")}</InlineTag> : null}
                        </span>
                      </div>
                    ))}
                  </div>
                </>
              ) : (
                <p className={NOTE}>{t("plugins.detectionNoRules")}</p>
              )}
            </section>
          </div>
        </DialogPrimitive.Content>
      </DialogPrimitive.Portal>
    </DialogPrimitive.Root>
  );
}
