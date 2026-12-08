import React, { useEffect, useState } from "react";
import { Input } from "./ui/input";
import { Button } from "./ui/button";
import { NavLink } from "react-router-dom";
import { Dialog, DialogClose, DialogContent, DialogFooter, DialogHeader, DialogTitle } from "./ui/dialog";
import { Popover, PopoverContent, PopoverTrigger } from "./ui/popover";
import { FormField } from "./ui/form-field";
import { SegmentedControl, SegmentedControlItem } from "./ui/segmented-control";
import { Separator } from "./ui/separator";
import {
  Info,
  LoaderCircle,
  Monitor,
  Moon,
  Radio,
  WifiOff,
  Sun,
  X,
} from "lucide-react";
import { apiPaths, apiURL, postJSON } from "../lib/api";
import { useJSON } from "../hooks/useJSON";
import { useRealtimeStatus } from "../hooks/useRealtimeStatus";
import { GitHubMark } from "./common/GitHubMark";
import { NavIcon } from "./NavIcon";
import { isLegacyActive, navGroups } from "../lib/nav";
import { languageOptions, useI18n } from "../lib/i18n";
import { RealtimeStatus } from "../lib/realtime";
import { useWriteMutation } from "../lib/mutations";
import { applyTheme, currentTheme, THEME_KEY, themeOptions } from "../lib/theme";
import { cn } from "../lib/utils";

/*
 * The rail.
 *
 * The destinations themselves are declared in lib/nav.js, because the page
 * header names the group a page belongs to and that label has to come from the
 * same list this renders.
 *
 * The rail is a grid column, not a fixed overlay: it is `w-[248px]` at desktop
 * width, steps down to the 72px icon rail under 1180px and to 64px under 720px,
 * and the page column takes whatever is left. The 72px step leaves 56px of
 * content between its 8px gutters, which is what the destination boxes are
 * measured against; that is why the horizontal padding is part of the rail's
 * own markup rather than a rule in a stylesheet.
 *
 * When the rail is icon-only the destination labels are `sr-only` rather than
 * `display: none`: the link still has a name for a screen reader and for the
 * browser's own tooltip, which is the difference between a clipped label and a
 * destination that announces as "link".
 */
const RAIL_WIDTH = "max-[1180px]:w-[72px] max-[720px]:w-[64px]";

// The box of one destination. The icon is sized and tinted here because a
// `NavIcon` renders an svg with no class of its own.
const NAV_ITEM =
  "group relative flex min-h-[34px] items-center gap-3 rounded-md px-2 text-base font-medium text-muted-foreground transition-colors outline-none hover:bg-accent hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring";
const NAV_ITEM_ACTIVE = "bg-brand-soft text-brand ring-1 ring-brand-border ring-inset";
// Icon-only: the label leaves the flow and the box centres its glyph.
const NAV_ITEM_ICON_ONLY = "min-h-10 justify-center px-0";
const NAV_ITEM_NARROW = "max-[1180px]:min-h-10 max-[1180px]:justify-center max-[1180px]:px-0";

const NAV_LABEL = "min-w-0 truncate";
const NAV_LABEL_ICON_ONLY = "sr-only";
const NAV_LABEL_NARROW = "max-[1180px]:sr-only";

const NAV_SECTION_LABEL =
  "px-2 pt-1 pb-2 text-label font-semibold tracking-[0.08em] text-faint uppercase";
const NAV_SECTION_LABEL_ICON_ONLY = "sr-only";
const NAV_SECTION_LABEL_NARROW = "max-[1180px]:sr-only";

const NAV_BADGE = "ml-auto min-w-[18px] rounded-pill bg-danger-solid px-[5px] text-center text-label leading-4 font-semibold text-[var(--on-danger)]";
const NAV_BADGE_ICON_ONLY = "absolute top-0.5 right-0.5 ml-0 px-[3px] text-[9px] leading-[13px]";
const NAV_BADGE_NARROW =
  "max-[1180px]:absolute max-[1180px]:top-0.5 max-[1180px]:right-0.5 max-[1180px]:ml-0 max-[1180px]:px-[3px] max-[1180px]:text-[9px] max-[1180px]:leading-[13px]";

export function PrimaryNav({ user, onLogout, collapsed = false, onToggleCollapsed }) {
  const { t } = useI18n();
  const [accountOpen, setAccountOpen] = useState(false);
  // The account button, as the place focus returns to after a form opened from
  // the panel closes. See PasswordDialog.
  const accountButtonRef = React.useRef(null);
  const [passwordOpen, setPasswordOpen] = useState(false);
  // The unread badge is a normal Monitor read, so it is push-fresh: it belongs
  // to the "events" realtime topic and refetches when the server says the feed
  // changed. This replaced a `setInterval(refresh, 60_000)` and a subscription
  // to the SSE stream, both of which the console socket makes redundant.
  const { data: eventSummary } = useJSON(apiURL(apiPaths.eventsSummary, { window: "all" }));
  // The console has no refresh timers left, so "is anything pushing to me?" is a
  // question the sidebar has to answer rather than one a spinner or a timer
  // used to. See lib/realtime.js for what the three states mean.
  const realtime = useRealtimeStatus();
  // The version and the repository link, at the foot of the rail. It reads the
  // same /api/about the About page does, through the console's query cache, so
  // the rail and the page share one request. The version lives
  // here rather than in the brand block because the rail is the one piece of
  // chrome every page renders, which is where the other tools of this kind put
  // it, and because it makes the About page one click from anywhere.
  const { data: about } = useJSON(apiPaths.about);

  const iconOnly = collapsed;

  return (
    <nav
      className={cn(
        "sticky top-0 z-30 row-span-2 flex h-dvh flex-col gap-2 overflow-hidden border-r border-border-subtle bg-[var(--rail-bg)] px-2 py-3",
        iconOnly ? "w-[72px]" : "w-[248px]",
        RAIL_WIDTH,
      )}
      aria-label={t("nav.primary")}
    >
      <div
        className={cn(
          "mb-2 flex items-center justify-between gap-2 border-b border-border-subtle px-2 pt-1 pb-3",
          iconOnly ? "justify-center px-0" : "max-[1180px]:justify-center max-[1180px]:px-0",
        )}
      >
        <div className={cn("flex min-w-0 items-center gap-2", iconOnly ? "hidden" : "max-[1180px]:hidden")}>
          <span
            className="grid size-7 flex-none place-items-center rounded-[9px] bg-brand-solid font-sans text-xs font-semibold tracking-[0.02em] text-primary-foreground"
            aria-hidden="true"
          >
            T
          </span>
          <strong className="truncate font-sans text-md font-semibold tracking-[-0.01em] text-foreground">Trajecta</strong>
        </div>
        <button
          className={cn(
            "grid size-[26px] flex-none cursor-pointer place-items-center rounded-sm border border-transparent bg-transparent p-0 text-faint transition-colors hover:bg-accent hover:text-foreground",
            iconOnly
              ? "size-[30px] border-border-subtle bg-secondary hover:border-brand-border hover:bg-brand-soft hover:text-brand"
              : "max-[1180px]:hidden",
          )}
          type="button"
          onClick={onToggleCollapsed}
          aria-label={collapsed ? t("nav.expandSidebar") : t("nav.collapseSidebar")}
          aria-expanded={!collapsed}
          title={collapsed ? t("nav.expandSidebar") : t("nav.collapseSidebar")}
        >
          <NavIcon name={collapsed ? "sidebar" : "sidebar-collapse"} />
        </button>
      </div>

      <div className="flex min-h-0 flex-col gap-4 overflow-x-hidden overflow-y-auto pb-2">
        {navGroups(user).map((group) => (
          <div className="flex flex-col gap-0.5" key={group.id}>
            <div
              className={cn(
                NAV_SECTION_LABEL,
                iconOnly && NAV_SECTION_LABEL_ICON_ONLY,
                iconOnly ? "" : NAV_SECTION_LABEL_NARROW,
              )}
            >
              {t(group.labelKey)}
            </div>
            {group.items.map((item) => {
              const label = t(item.labelKey);
              return (
                <NavLink
                  key={item.to}
                  to={item.to}
                  // The rail is icons only below 1180px, where the label is in the
                  // accessibility tree but clipped out of sight. `title` keeps it
                  // one gesture away on the desktop icon rail.
                  title={label}
                  className={({ isActive }) =>
                    cn(NAV_ITEM, NAV_ITEM_NARROW, iconOnly && NAV_ITEM_ICON_ONLY, (isActive || isLegacyActive(item.to)) && NAV_ITEM_ACTIVE)
                  }
                >
                  {({ isActive }) => {
                    const active = isActive || isLegacyActive(item.to);
                    return (
                      <>
                        {/* The glyph's colour follows the row: tertiary at rest,
                            foreground on hover, brand when the entry is the one
                            being read. It is set on the svg because a variant on
                            the parent would have to fight the row's own colour. */}
                        <NavIcon
                          name={item.icon}
                          size={16}
                          className={cn("flex-none transition-colors", active ? "text-brand" : "text-faint group-hover:text-muted-foreground")}
                        />
                        <span className={cn(NAV_LABEL, iconOnly && NAV_LABEL_ICON_ONLY, iconOnly ? "" : NAV_LABEL_NARROW)}>{label}</span>
                        {item.badge === "events" && Number(eventSummary?.unread || 0) > 0 ? (
                          <span className={cn(NAV_BADGE, iconOnly && NAV_BADGE_ICON_ONLY, iconOnly ? "" : NAV_BADGE_NARROW)}>
                            {formatBadgeCount(eventSummary.unread)}
                          </span>
                        ) : null}
                      </>
                    );
                  }}
                </NavLink>
              );
            })}
          </div>
        ))}
      </div>

      {/* One popover root wraps the rail button and the panel it opens. Radix
          portals the panel and positions it against the button, which is what
          lets it hang over the page instead of being clamped to the rail's
          width, and it hands focus back to the button on close, which only
          works when the two share a root. */}
      <Popover open={accountOpen} onOpenChange={setAccountOpen}>
        <div className="relative border-t border-border-subtle pt-2">
          {/* One row, not two: the build, the socket state and the repository
              link are three glyphs of the same kind and each is one line tall,
              so stacking them spent a whole extra row of the rail on an icon. */}
          <NavFooter about={about} status={realtime} iconOnly={iconOnly} />
          <PopoverTrigger asChild>
            <button
              ref={accountButtonRef}
              className={cn(
                "flex w-full cursor-pointer items-center gap-2 rounded-md border border-transparent bg-transparent p-2 text-left transition-colors hover:bg-accent",
                iconOnly ? "justify-center p-0" : "max-[1180px]:justify-center max-[1180px]:p-0",
              )}
              type="button"
              aria-label={t("account.openAccount")}
              title={collapsed ? displayName(user) : undefined}
            >
              <span className="grid size-[26px] flex-none place-items-center rounded-pill bg-[var(--surface-3)] text-label font-semibold text-muted-foreground">
                {initials(user)}
              </span>
              <span className={cn("flex min-w-0 flex-col leading-tight", iconOnly ? "hidden" : "max-[1180px]:hidden")}>
                <strong className="truncate text-sm font-medium text-foreground">{displayName(user)}</strong>
                <small className="truncate text-label text-faint">{user?.role || t("account.roleFallback")}</small>
              </span>
            </button>
          </PopoverTrigger>
        </div>

        <AccountPanel
          user={user}
          onLogout={onLogout}
          onPassword={() => {
            setPasswordOpen(true);
            setAccountOpen(false);
          }}
        />
      </Popover>

      {passwordOpen ? <PasswordDialog returnFocusTo={accountButtonRef} onClose={() => setPasswordOpen(false)} /> : null}
    </nav>
  );
}

/**
 * The foot of the rail: which build this is, whether the socket is pushing, and
 * where the project lives - one row, three glyphs.
 *
 * This is the shape open-source consoles converge on, and it earns its place
 * twice over. The version answers "what am I running" without a detour through a
 * menu, and it is the entry point to 关于. The GitHub mark answers "where do I
 * report this", which is the question an operator has at the moment they notice
 * something wrong - and it is a plain link rather than a button, so it opens the
 * repository in a new tab and never navigates the console away from a
 * half-finished investigation.
 *
 * The socket state belongs here rather than on a row of its own above the
 * account button: all three are quiet, permanently visible facts about the
 * console, and each is one glyph wide, so a second row bought nothing but spent
 * height the rail could give the destinations.
 */
function NavFooter({ about, status, iconOnly = false }) {
  const { t } = useI18n();
  const version = String(about?.version || "").trim();
  const narrow = iconOnly ? "justify-center gap-0 px-0" : "max-[1180px]:justify-center max-[1180px]:gap-0 max-[1180px]:px-0";
  const glyph = iconOnly ? "w-[18px] justify-center px-0" : "max-[1180px]:w-[18px] max-[1180px]:justify-center max-[1180px]:px-0";
  return (
    <div className={cn("flex items-center justify-between gap-1 px-2 pb-1", narrow)}>
      <NavLink
        to="/about"
        className={cn(
          "flex min-w-0 items-center gap-1.5 rounded-sm px-1.5 py-[3px] text-label text-faint transition-colors outline-none hover:bg-accent hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring",
          glyph,
        )}
        title={version ? `${t("about.title")} · ${version}` : t("about.title")}
        aria-label={t("about.openAbout")}
      >
        <Info size={14} aria-hidden="true" className="flex-none" />
        <span className={cn("truncate", iconOnly ? "hidden" : "max-[1180px]:hidden")}>{version || t("about.versionUnknown")}</span>
      </NavLink>
      <div className={cn("flex flex-none items-center gap-0.5", iconOnly && "gap-0")}>
        <RealtimeIndicator status={status} iconOnly={iconOnly} />
        {about?.repository ? (
          <a
            className={cn(
              "grid size-[26px] flex-none place-items-center rounded-sm text-faint transition-colors outline-none hover:bg-accent hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring",
              glyph,
            )}
            href={about.repository}
            target="_blank"
            rel="noreferrer"
            title={t("about.openRepository")}
            aria-label={t("about.openRepository")}
          >
            <GitHubMark size={15} />
          </a>
        ) : null}
      </div>
    </div>
  );
}

/**
 * The account surface is a panel that opens upwards from the rail button.
 *
 * It was a centred dialog before that, and a hand-positioned popover clamped to
 * the rail before that. Neither is what this is: surface attached to the button
 * that opened it, hanging over the page so its content is measured against the
 * viewport rather than against the 232px rail. Radix flips it when there is no
 * room above, so the same markup works with the rail collapsed and on a phone.
 *
 * The theme and the language live here rather than behind a Preferences dialog.
 * Each is one choice out of several, so each is a radio group, and neither is a
 * page-level decision that deserves a modal: a reader who wants the light theme
 * should not have to open one to get it. The panel stays open across a pick, so
 * both can be set before it is dismissed, and the arrows move within a group
 * instead of walking out of the panel.
 *
 * Both are segmented strips rather than lists of full-width rows. Three stacked
 * 39px rows for one three-way choice read as three buttons to press, and the
 * glyph is the affordance: the theme picker is the sun, the moon and the
 * display, each with its name in the tooltip and as its accessible name, and the
 * language picker is the two language tags. Neither is a row of `aria-pressed`
 * buttons - they are one radio group each - so the keyboard and the announced
 * state stay what they were.
 */
// The three states as one glyph each, plus the sentence the tooltip and the
// accessible name both use.
const REALTIME_GLYPHS = {
  [RealtimeStatus.CONNECTED]: { Icon: Radio, key: "realtime.connected", tone: "text-success" },
  [RealtimeStatus.CONNECTING]: { Icon: LoaderCircle, key: "realtime.connecting", tone: "text-faint" },
  [RealtimeStatus.RETRYING]: { Icon: WifiOff, key: "realtime.retrying", tone: "text-warning" },
};

// A status, not a control: the glyph is the state, the tooltip is the sentence,
// and `aria-live` announces a reconnect to a reader who is not looking at it.
// Rail space is the scarce thing here, so the indicator is one icon wide at
// every width and the word lives in the tooltip rather than beside it.
function RealtimeIndicator({ status, iconOnly = false }) {
  const { t } = useI18n();
  const { Icon, key, tone } = REALTIME_GLYPHS[status] || REALTIME_GLYPHS[RealtimeStatus.CONNECTING];
  const label = t(key);
  const glyph = iconOnly ? "w-[18px] justify-center px-0" : "max-[1180px]:w-[18px] max-[1180px]:justify-center max-[1180px]:px-0";
  return (
    <span
      className={cn("grid size-[26px] flex-none cursor-default place-items-center rounded-sm", tone, glyph)}
      role="status"
      aria-live="polite"
      data-status={status}
      title={label}
      aria-label={label}
    >
      <Icon size={15} aria-hidden="true" className={status === RealtimeStatus.CONNECTING ? "animate-spin" : undefined} />
    </span>
  );
}

// One row of the account panel. Utilities rather than a legacy class so the row
// and the radio items above it hover the same way.
const PANEL_ACTION =
  "flex w-full cursor-pointer appearance-none items-center gap-3 rounded-md border-0 bg-transparent px-2 py-2 font-sans text-sm text-muted-foreground outline-none hover:bg-accent hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring";

// The label above a small choice inside the panel.
const PANEL_LABEL = "px-2 pt-1 pb-1 font-sans text-label font-medium text-faint";

export function AccountPanel({ user, onLogout, onPassword }) {
  const { t } = useI18n();
  return (
    <PopoverContent side="top" align="start" sideOffset={10} aria-label={t("account.openAccount")} className="w-[272px]">
      <div className="flex min-w-0 items-center gap-3 px-2 py-1.5">
        <span className="grid size-[34px] flex-none place-items-center rounded-pill bg-[var(--surface-3)] text-sm font-semibold text-muted-foreground">
          {initials(user)}
        </span>
        <div className="min-w-0 flex-1">
          <strong className="block truncate font-sans text-sm font-medium text-foreground">{displayName(user)}</strong>
          <span className="block truncate text-label text-faint">
            {user?.role || t("account.roleFallback")} · {user?.scope || t("account.scopeFallback")}
          </span>
        </div>
      </div>
      <Separator className="my-1.5" />
      <p className={PANEL_LABEL}>{t("preferences.theme")}</p>
      <ThemePicker />
      <Separator className="my-1.5" />
      <p className={PANEL_LABEL}>{t("preferences.language")}</p>
      <LanguagePicker />
      <Separator className="my-1.5" />
      <button className={PANEL_ACTION} type="button" onClick={onPassword}>
        <NavIcon name="lock" />
        <span>{t("account.changePassword")}</span>
      </button>
      <button className={cn(PANEL_ACTION, "text-danger hover:text-danger")} type="button" onClick={onLogout}>
        <NavIcon name="logout" />
        <span>{t("account.signOut")}</span>
      </button>
    </PopoverContent>
  );
}

// The glyph for a theme preference. `system` is the display itself rather than
// a third colour, because that is what the option means: follow the machine.
const THEME_ICONS = { system: Monitor, dark: Moon, light: Sun };

function ThemePicker() {
  const { t } = useI18n();
  const [theme, setTheme] = useState(() => currentTheme());

  useEffect(() => {
    applyTheme(theme);
  }, [theme]);

  return (
    <SegmentedControl
      className="w-full"
      value={theme}
      aria-label={t("preferences.theme")}
      onValueChange={(next) => {
        window.localStorage.setItem(THEME_KEY, next);
        setTheme(next);
      }}
    >
      {themeOptions.map((option) => {
        const Icon = THEME_ICONS[option.value] || Sun;
        const label = t(`theme.${option.value}`);
        return (
          <SegmentedControlItem
            key={option.value}
            value={option.value}
            active={theme === option.value}
            className="flex-1 justify-center py-1.5"
            aria-label={label}
            title={label}
          >
            <Icon size={16} aria-hidden="true" />
          </SegmentedControlItem>
        );
      })}
    </SegmentedControl>
  );
}

function LanguagePicker() {
  const { language, setLanguage, t } = useI18n();
  return (
    <SegmentedControl
      className="w-full"
      value={language}
      aria-label={t("preferences.language")}
      onValueChange={setLanguage}
    >
      {languageOptions.map((option) => (
        // The tag is the label here: "中" and "EN" say which language a pick
        // switches to faster than a flag or a glyph could, and the tooltip has
        // the full name the dictionary gives it.
        <SegmentedControlItem
          key={option.value}
          value={option.value}
          active={language === option.value}
          className="flex-1 justify-center py-1.5"
          aria-label={option.label}
          title={option.label}
        >
          {option.short || option.label}
        </SegmentedControlItem>
      ))}
    </SegmentedControl>
  );
}

const DIALOG_EYEBROW = "m-0 mb-1 font-sans text-label font-semibold tracking-[0.08em] text-faint uppercase";

function PasswordDialog({ onClose, returnFocusTo }) {
  const { t } = useI18n();
  const [currentPassword, setCurrentPassword] = useState("");
  const [newPassword, setNewPassword] = useState("");
  const changePassword = useWriteMutation({
    mutationFn: () => postJSON(apiPaths.authPassword, { current_password: currentPassword, new_password: newPassword }),
    success: "password.updated",
    error: "password.failed",
    onSuccess: () => {
      setCurrentPassword("");
      setNewPassword("");
    },
  });

  const submit = (event) => {
    event.preventDefault();
    changePassword.mutate();
  };

  // The form sits inside the dialog rather than being the dialog element itself:
  // Radix clones its content element when `asChild` is used, and a form as the
  // content root bought nothing.
  return (
    <Dialog open onOpenChange={(next) => (next ? undefined : onClose())}>
      <DialogContent
        aria-labelledby="password-title"
        onCloseAutoFocus={(event) => {
          // Radix hands focus back to the trigger it owns. This form has none -
          // it is opened from the account panel, so the menu item that opened it
          // is already unmounted - and without this the reader would be dropped
          // on <body> at the top of the document.
          event.preventDefault();
          returnFocusTo?.current?.focus();
        }}
      >
        <form onSubmit={submit}>
          <DialogHeader>
            <div>
              <p className={DIALOG_EYEBROW}>{t("password.eyebrow")}</p>
              <DialogTitle id="password-title">{t("password.title")}</DialogTitle>
            </div>
            <DialogClose asChild>
              <Button variant="default" size="icon" type="button" aria-label={t("common.close")}>
                <X size={14} aria-hidden="true" />
              </Button>
            </DialogClose>
          </DialogHeader>
          <FormField label={t("password.current")} className="mb-3">
            <Input type="password" autoComplete="current-password" value={currentPassword} onChange={(event) => setCurrentPassword(event.target.value)} />
          </FormField>
          <FormField label={t("password.next")} className="mb-3">
            <Input type="password" autoComplete="new-password" value={newPassword} onChange={(event) => setNewPassword(event.target.value)} />
          </FormField>
          <DialogFooter>
            <Button variant="ghost" type="button" onClick={onClose}>
              {t("password.cancel")}
            </Button>
            <Button variant="primary" type="submit">
              {t("password.update")}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

function displayName(user) {
  return user?.username || "Monitor user";
}

function initials(user) {
  return displayName(user).slice(0, 2).toUpperCase();
}

function formatBadgeCount(value) {
  const count = Number(value || 0);
  return count > 99 ? "99+" : String(count);
}
