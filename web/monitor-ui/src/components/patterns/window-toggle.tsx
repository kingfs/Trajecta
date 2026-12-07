import { SegmentedControl, SegmentedControlItem } from "@/components/ui/segmented-control";
import { useI18n } from "@/lib/i18n";
import { MONITOR_WINDOW_OPTIONS } from "@/lib/monitor";

/*
 * WindowToggle is the shared time-window picker: one of today, 7d, 30d or all.
 *
 * It takes its labels from the dictionary. Every analytics page used to print
 * the raw option value ("today", "7d"), which meant the same control read
 * differently from the rest of the Chinese UI, and five of them still did until
 * this picker was the only one left.
 *
 * It is a radio group rather than a tab strip: the options are one choice out of
 * a few that refilters the page, not sections of it, and `SegmentedControl`
 * implements the arrow-key behaviour that role promises.
 */
export type WindowToggleProps = {
  value: string;
  onChange: (value: string) => void;
  /** Accessible name of the group; defaults to the dictionary's "time window". */
  label?: string;
};

export function WindowToggle({ value, onChange, label }: WindowToggleProps) {
  const { t } = useI18n();
  return (
    <SegmentedControl value={value} onValueChange={onChange} aria-label={label || t("common.windowLabel")}>
      {MONITOR_WINDOW_OPTIONS.map((option) => (
        <SegmentedControlItem key={option} value={option} active={value === option}>
          {t(`common.window.${option}`)}
        </SegmentedControlItem>
      ))}
    </SegmentedControl>
  );
}
