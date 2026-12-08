import React from "react";
import { X } from "lucide-react";
import { Button } from "../ui/button";
import { Badge } from "../ui/badge";
import { Switch } from "../common/Controls";
import { Sheet, SheetContent, SheetSection, SheetSectionTitle } from "../ui/sheet";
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
  const points = Array.isArray(item.points) ? item.points : [];
  return (
    <Sheet open={open} onOpenChange={(next) => (next ? undefined : onClose())}>
      <SheetContent title={localizedName(item, language)} hideTitle closeLabel={t("common.close")}>
        <header className="sticky top-0 z-10 flex shrink-0 items-start justify-between gap-3 border-b border-border-subtle bg-card px-4 py-3">
          <div className="min-w-0">
            <p className="m-0 text-label font-semibold tracking-[0.08em] text-faint uppercase">{t("plugins.tabDetection")}</p>
            <div className="flex min-w-0 flex-wrap items-center gap-2">
              <h2 className="m-0 min-w-0 truncate text-base font-semibold text-foreground">{localizedName(item, language)}</h2>
              {item.kind ? <Badge tone="accent">{t(`plugins.kind.${item.kind}`)}</Badge> : null}
            </div>
          </div>
          <div className="flex shrink-0 items-center gap-2">
            {item.always_on ? (
              <Badge tone="success">{t("plugins.detectionAlwaysOn")}</Badge>
            ) : onToggle ? (
              <Switch checked={Boolean(enabled)} disabled={toggleDisabled} onChange={onToggle} label={t("plugins.enableSwitch")} />
            ) : null}
            <Button variant="default" size="icon" type="button" aria-label={t("common.close")} onClick={onClose}>
              <X size={14} aria-hidden="true" />
            </Button>
          </div>
        </header>

        <SheetSection>
          {localizedDescription(item, language) ? (
            <p className="m-0 text-sm leading-relaxed text-muted-foreground">{localizedDescription(item, language)}</p>
          ) : null}
          {item.always_on ? (
            <p className="m-0 mt-2 rounded-md border border-border-subtle bg-secondary px-3 py-2 text-xs leading-relaxed text-muted-foreground">
              {t("plugins.detectionAlwaysOnHint")}
            </p>
          ) : null}
        </SheetSection>

        <SheetSection>
          <SheetSectionTitle>{t("plugins.detectionRuntime")}</SheetSectionTitle>
          <dl className="m-0 grid grid-cols-[7rem_minmax(0,1fr)] items-center gap-y-2">
            <dt className="text-xs text-muted-foreground">{t("plugins.detectionContract")}</dt>
            <dd className="m-0 flex flex-wrap items-center gap-1.5">
              <Badge>{t(`plugins.contract.${item.contract}`)}</Badge>
            </dd>
            <dt className="text-xs text-muted-foreground">{t("plugins.detectionLanes")}</dt>
            <dd className="m-0 flex flex-wrap items-center gap-1.5">
              {orderedDetectorLanes(item.lanes).map((lane) => (
                <Badge key={lane} tone={lane === "hot" ? "warning" : "default"}>
                  {t(`plugins.lane.${lane}`)}
                </Badge>
              ))}
            </dd>
            {item.builtin ? (
              <>
                <dt className="text-xs text-muted-foreground">{t("plugins.detectionOrigin")}</dt>
                <dd className="m-0"><Badge tone="success">{t("plugins.detectionBuiltin")}</Badge></dd>
              </>
            ) : null}
          </dl>
        </SheetSection>

        <SheetSection>
          <SheetSectionTitle>{t("plugins.detectionPoints")}</SheetSectionTitle>
          <p className="m-0 mb-2 text-xs leading-relaxed text-muted-foreground">{t("plugins.detectionPointsHint")}</p>
          {points.length ? (
            <div className="flex flex-wrap gap-1.5">
              {points.map((point) => (
                <code key={point} title={point} className="rounded-xs border border-border-subtle bg-[var(--surface-inset)] px-1.5 py-0.5 font-mono text-xs text-foreground">
                  {point}
                </code>
              ))}
            </div>
          ) : (
            <p className="m-0 text-xs text-muted-foreground">{t("plugins.detectionNoPoints")}</p>
          )}
        </SheetSection>

        {item.id === SECRETMASK_ID ? (
          <SheetSection>
            <SheetSectionTitle>{t("plugins.detectionSettings")}</SheetSectionTitle>
            <div className="flex items-start justify-between gap-3">
              <div className="min-w-0">
                <strong className="text-sm font-medium text-foreground">{t("plugins.detectionPiiToggle")}</strong>
                <p className="m-0 mt-1 text-xs leading-relaxed text-muted-foreground">{t("plugins.detectionPiiHint")}</p>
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
          </SheetSection>
        ) : null}

        <SheetSection>
          <SheetSectionTitle>{t("plugins.detectionRules")}</SheetSectionTitle>
          {rules.length ? (
            <>
              <p className="m-0 mb-2 text-xs text-muted-foreground">{t("plugins.detectionRulesCount", { count: rules.length })}</p>
              <div className="flex flex-col">
                {rules.map((rule) => (
                  <div key={rule.name} className="flex min-w-0 items-center justify-between gap-3 border-b border-border-subtle py-1.5 last:border-b-0">
                    <code className="min-w-0 truncate font-mono text-xs text-foreground" title={rule.name}>{rule.name}</code>
                    <span className="flex shrink-0 items-center gap-1.5">
                      {rule.kind ? <Badge>{rule.kind}</Badge> : null}
                      {rule.vendor ? <span className="text-xs text-faint">{rule.vendor}</span> : null}
                      {rule.report_only ? <Badge tone="warning">{t("plugins.detectionReportOnly")}</Badge> : null}
                    </span>
                  </div>
                ))}
              </div>
            </>
          ) : (
            <p className="m-0 text-xs text-muted-foreground">{t("plugins.detectionNoRules")}</p>
          )}
        </SheetSection>
      </SheetContent>
    </Sheet>
  );
}
