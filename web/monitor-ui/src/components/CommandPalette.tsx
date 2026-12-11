import { useQueryClient } from "@tanstack/react-query";
import { useMemo } from "react";
import { useNavigate } from "react-router-dom";
import { NavIcon } from "@/components/NavIcon";
import { Command, CommandEmpty, CommandGroup, CommandInput, CommandItem, CommandList } from "@/components/ui/command";
import { Dialog, DialogContent, DialogDescription, DialogTitle } from "@/components/ui/dialog";
import type { AuthUser } from "@/lib/auth";
import { useI18n } from "@/lib/i18n";
import { navGroups } from "@/lib/nav";
import { applyTheme, currentTheme, THEME_KEY } from "@/lib/theme";

/*
 * ⌘K / Ctrl K quick navigation.
 *
 * A console with ten destinations and a tab strip on half of them is still a
 * console where "where is the routing page?" costs a rail scan. The palette is
 * the standard answer for that, and for this product it also has to be the
 * action surface: refreshing a page's data or switching the theme should not
 * require finding the one control that owns it.
 *
 * The list is generated from lib/nav, so it cannot drift from the rail. Only
 * the three actions are local. There is no separate index to maintain, and a
 * destination added to the rail appears here on the next render.
 *
 * cmdk owns what the hand-written version had to implement: the filtering, the
 * arrow-key model with focus staying in the input, and the
 * `aria-activedescendant` wiring. Escape, focus trapping, the portal and focus
 * return are Radix Dialog's.
 */
type PaletteItem = {
  id: string;
  label: string;
  detail: string;
  icon: string;
  /** The text a query matches against: the name, its group and its address. */
  value: string;
  run: () => void;
};

export function CommandPalette({
  open,
  onOpenChange,
  user,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  user: AuthUser | null;
}) {
  const { t, language, setLanguage } = useI18n();
  const navigate = useNavigate();
  const queryClient = useQueryClient();

  const groups = useMemo(() => {
    const destinations = navGroups(user).map((group) => {
      const heading = t(group.labelKey);
      return {
        id: group.id,
        heading,
        items: group.items.map((item): PaletteItem => {
          const label = t(item.labelKey);
          return {
            id: item.to,
            label,
            detail: item.to,
            icon: item.icon,
            value: `${label} ${heading} ${item.to}`,
            run: () => navigate(item.to),
          };
        }),
      };
    });
    const actionHeading = t("palette.actions");
    const actions: PaletteItem[] = [
      {
        id: "action-refresh",
        label: t("palette.refresh"),
        detail: "",
        icon: "refresh",
        value: `${t("palette.refresh")} ${actionHeading}`,
        run: () => void queryClient.invalidateQueries(),
      },
      {
        id: "action-theme",
        label: t("palette.toggleTheme"),
        detail: "",
        icon: "theme",
        value: `${t("palette.toggleTheme")} ${actionHeading}`,
        run: () => {
          const next = currentTheme() === "dark" ? "light" : "dark";
          window.localStorage.setItem(THEME_KEY, next);
          applyTheme(next);
        },
      },
      {
        id: "action-language",
        label: t("palette.toggleLanguage"),
        detail: "",
        icon: "language",
        value: `${t("palette.toggleLanguage")} ${actionHeading}`,
        run: () => void setLanguage(language === "zh-CN" ? "en" : "zh-CN"),
      },
    ];
    return [...destinations, { id: "actions", heading: actionHeading, items: actions }];
  }, [language, navigate, queryClient, setLanguage, t, user]);

  const choose = (item: PaletteItem) => {
    onOpenChange(false);
    item.run();
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent
        className="command-dialog nav-modal"
        aria-label={t("palette.title")}
        style={{ top: "12vh", translate: "-50% 0", width: "min(640px, calc(100vw - 32px))", maxWidth: "none", padding: 0 }}
      >
        <DialogTitle className="sr-only">{t("palette.title")}</DialogTitle>
        <DialogDescription className="sr-only">{t("palette.placeholder")}</DialogDescription>
        <Command loop>
          <CommandInput autoFocus placeholder={t("palette.placeholder")} aria-label={t("palette.placeholder")} />
          <CommandList>
            <CommandEmpty>{t("palette.empty")}</CommandEmpty>
            {groups.map((group) => (
              <CommandGroup key={group.id} heading={group.heading}>
                {group.items.map((item) => (
                  <CommandItem key={item.id} value={item.value} onSelect={() => choose(item)}>
                    <NavIcon name={item.icon} size={16} />
                    <span>{item.label}</span>
                    {item.detail ? <span className="command-item-path ml-auto text-xs text-faint">{item.detail}</span> : null}
                  </CommandItem>
                ))}
              </CommandGroup>
            ))}
          </CommandList>
        </Command>
        <div className="command-foot" aria-hidden="true">
          <kbd className="command-key">↑</kbd>
          <kbd className="command-key">↓</kbd>
          <span>{t("palette.move")}</span>
          <kbd className="command-key">↵</kbd>
          <span>{t("palette.openHint")}</span>
        </div>
      </DialogContent>
    </Dialog>
  );
}
