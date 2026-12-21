import { InlineTag, type InlineTagTone } from "@/components/patterns/badges";
import { useI18n } from "@/lib/i18n";

/*
 * The per-protocol chip row shared by the channel overview (union over enabled
 * models) and each model card (that model's interfaces). The unknown chip keeps
 * an undetected model from looking like a model with no interfaces at all.
 */
export type InterfaceChip = {
  key: string;
  labelKey: string;
  tone: string;
};

export type InterfaceChipRowProps = {
  chips?: InterfaceChip[];
  label?: string;
};

export function InterfaceChipRow({ chips, label = "" }: InterfaceChipRowProps) {
  const { t } = useI18n();
  if (!chips?.length) {
    return null;
  }
  return (
    // biome-ignore lint/a11y/useSemanticElements: the chip row is a div/span pair the legacy sheet styles; a list element would change the box every rule is written against.
    <div className="channel-interface-chips flex min-w-0 flex-wrap items-center gap-1.5" role="list" aria-label={label || undefined}>
      {chips.map((chip) => {
        return (
          // biome-ignore lint/a11y/useSemanticElements: one chip is a span the legacy sheet styles; an <li> would change the box.
          <span key={chip.key} role="listitem">
            <InlineTag tone={chip.tone as InlineTagTone}>{t(chip.labelKey)}</InlineTag>
          </span>
        );
      })}
    </div>
  );
}
