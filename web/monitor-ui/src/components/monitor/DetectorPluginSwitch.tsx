import { InlineTag } from "@/components/patterns/badges";
import { Switch } from "@/components/patterns/switch-control";
import { useI18n } from "@/lib/i18n";

/*
 * The catalog row reads only these two flags: `always_on` marks the compiled
 * infrastructure (the credential/PII union machine) that cannot be switched
 * off, and `enabled` is the toggle state of everything else. The call sites
 * pass their richer catalog row, which is structurally assignable.
 */
export type DetectorPluginSwitchItem = {
  enabled?: boolean;
  always_on?: boolean;
};

export type DetectorPluginSwitchProps = {
  item: DetectorPluginSwitchItem;
  disabled?: boolean;
  onChange?: (next: boolean) => void;
  label?: string;
};

/**
 * The one control both plugin screens render: an enable switch for a toggleable
 * plugin, or an always-on badge for compiled infrastructure (the credential/PII
 * union machine). Keeping this in one component is what prevents the two
 * screens from disagreeing about which plugins can be switched off.
 */
export function DetectorPluginSwitch({ item, disabled = false, onChange, label }: DetectorPluginSwitchProps) {
  const { t } = useI18n();
  if (item.always_on) {
    return <InlineTag tone="green">{t("plugins.detectionAlwaysOn")}</InlineTag>;
  }
  return <Switch checked={Boolean(item.enabled)} disabled={disabled} onChange={onChange} label={label || t("plugins.enableSwitch")} />;
}
