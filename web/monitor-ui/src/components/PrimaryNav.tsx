import { Info, LoaderCircle, Lock, LogOut, type LucideIcon, Monitor, Moon, Radio, Search, Sun, WifiOff, X } from "lucide-react";
import { type MouseEvent, useEffect, useRef, useState } from "react";
import { NavLink } from "react-router-dom";
import { NavIcon } from "@/components/NavIcon";
import { GitHubMark } from "@/components/patterns/github-mark";
import { Button } from "@/components/ui/button";
import { Dialog, DialogClose, DialogContent, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { SegmentedControl, SegmentedControlItem } from "@/components/ui/segmented-control";
import { Separator } from "@/components/ui/separator";
import { useJSON } from "@/hooks/useJSON";
import { useMediaQuery } from "@/hooks/useMediaQuery";
import { useRealtimeStatus } from "@/hooks/useRealtimeStatus";
import { apiPaths, apiURL } from "@/lib/api";
import { type PasswordChangeInput, passwordChangeInputSchema } from "@/lib/api/writeSchemas";
import { type AuthUser, useAuth } from "@/lib/auth";
import { languageOptions, useI18n } from "@/lib/i18n";
import { useWriteMutation } from "@/lib/mutations";
import { isLegacyActive, navGroups } from "@/lib/nav";
import { RealtimeStatus } from "@/lib/realtime";
import { applyTheme, currentTheme, THEME_KEY, type ThemePreference, themeOptions } from "@/lib/theme";
import { cn } from "@/lib/utils";

const PALETTE_SHORTCUT = typeof navigator !== "undefined" && /Mac|iPhone|iPad/.test(navigator.platform) ? "⌘K" : "Ctrl K";

/*
 * The band of widths in which the rail keeps its icons and gives up its labels.
 * 720px is where the shell stops drawing a rail at all (AppShell swaps it for a
 * drawer), and 1180px is where the stylesheet narrows the column to
 * `--sidebar-width-collapsed`, so the labels have nowhere to go in between.
 *
 * It is read in JavaScript rather than written as a media query because the
 * icon-only layout is not one declaration but a dozen - every row's alignment,
 * every label, the badge, the footer - and a second copy of each inside a media
 * query is exactly the pair that drifts. The snapshot is read during render, so
 * the first paint is already the right layout and a resize is a re-render.
 */
const NARROW_RAIL_QUERY = "(min-width: 720px) and (max-width: 1180px)";

/** The two reads the rail makes for itself. */
type EventSummary = { unread?: number };
type About = { version?: string; repository?: string };

type PrimaryNavProps = {
  user: AuthUser | null;
  onLogout: () => void;
  /** The stored collapsed flag. Ignored by the drawer copy, which is always expanded. */
  collapsed?: boolean;
  /** Omitted by the drawer copy: there is no rail to collapse inside a sheet. */
  onToggleCollapsed?: () => void;
  onOpenPalette?: () => void;
  variant?: "rail" | "drawer";
  /** Called when a destination is chosen, so a drawer can close in the same commit as the navigation. */
  onNavigate?: () => void;
};

/**
 * The rail.
 *
 * The destinations themselves are declared in lib/nav.js, because the page
 * header names the group a page belongs to and that label has to come from the
 * same list this renders.
 *
 * The class names the tests and the legacy sheets key on (`nav-item`,
 * `nav-footer`, `account-trigger`, ...) are kept as hooks; what they used to
 * style is now spelled out in utilities, which is what lets the same component
 * render inside the mobile drawer, where the shell's own collapsed rules do not
 * reach and the legacy `@media` rules would hide every label.
 */
export function PrimaryNav({
  user,
  onLogout,
  collapsed = false,
  onToggleCollapsed,
  onOpenPalette,
  variant = "rail",
  onNavigate,
}: PrimaryNavProps) {
  const { t } = useI18n();
  // The unread badge is a normal Monitor read, so it is push-fresh: it belongs
  // to the "events" realtime topic and refetches when the server says the feed
  // changed. This replaced a `setInterval(refresh, 60_000)` and a subscription
  // to the SSE stream, both of which the console socket makes redundant.
  const { data: eventSummary } = useJSON<EventSummary>(apiURL(apiPaths.eventsSummary, { window: "all" }));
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
  const { data: about } = useJSON<About>(apiPaths.about);

  const isNarrow = useMediaQuery(NARROW_RAIL_QUERY);
  const isDrawer = variant === "drawer";
  // The two icon-only layouts are the same picture; only the row height differs,
  // because the narrow rail is what a thumb is aiming at.
  const iconOnly = !isDrawer && (collapsed || isNarrow);
  const narrowRail = iconOnly && !collapsed;

  const groups = navGroups(user);

  return (
    <nav className="primary-nav flex h-full min-h-0 flex-col gap-2" aria-label={t("nav.primary")}>
      <div
        className={cn(
          "nav-brand mb-2 flex items-center justify-between gap-2 border-b border-border-subtle px-2 pt-1 pb-3",
          iconOnly && "justify-center",
          // The drawer's close button is the sheet primitive's own, parked in the
          // top-right corner; the brand row is the only thing that can sit under it.
          isDrawer && "pr-9",
        )}
      >
        <div className={cn("nav-brand-copy flex min-w-0 items-center gap-2", iconOnly && collapsed && "hidden")}>
          <span
            className="nav-brand-mark grid size-7 flex-none place-items-center rounded-(--radius-md) bg-[linear-gradient(150deg,color-mix(in_srgb,var(--accent-solid)_78%,white),var(--accent-solid))] text-xs font-semibold tracking-[0.02em] text-primary-foreground shadow-[0_4px_12px_-4px_color-mix(in_srgb,var(--accent-solid)_70%,transparent)]"
            aria-hidden="true"
          >
            T
          </span>
          <strong
            className={cn("font-mono text-sm font-semibold tracking-[0.01em] whitespace-nowrap text-foreground", narrowRail && "hidden")}
          >
            Trajecta
          </strong>
        </div>
        {isDrawer ? null : (
          <button
            className={cn(
              "sidebar-toggle grid size-[26px] flex-none cursor-pointer place-items-center rounded-sm border border-transparent bg-transparent p-0 text-faint transition-colors outline-none hover:bg-accent hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring",
              // Collapsed: the toggle is the only way back out of the rail, so it
              // takes the brand mark's place and gets a visible edge.
              collapsed && "size-[30px] border-border-subtle bg-secondary hover:border-brand-border hover:bg-brand-soft hover:text-brand",
              // Narrow: the rail is already as narrow as it gets, so there is
              // nothing left for the toggle to do.
              narrowRail && "hidden",
            )}
            type="button"
            onClick={onToggleCollapsed}
            aria-label={collapsed ? t("nav.expandSidebar") : t("nav.collapseSidebar")}
            title={collapsed ? t("nav.expandSidebar") : t("nav.collapseSidebar")}
          >
            <NavIcon name={collapsed ? "sidebar" : "sidebar-collapse"} />
          </button>
        )}
      </div>

      {/* The quick-jump control sits above the destinations rather than in the
          page header: it is rail chrome, it has to survive every route, and the
          header is already the one place a page spends on its own controls. */}
      <button
        className={cn(
          "nav-search mb-2 flex min-h-[34px] w-full cursor-pointer items-center gap-2 rounded-md border border-border-subtle bg-card px-2 text-left font-sans text-sm leading-none text-faint transition-colors outline-none hover:border-border hover:bg-secondary hover:text-muted-foreground focus-visible:border-brand-border focus-visible:shadow-[0_0_0_3px_var(--accent-soft)]",
          iconOnly && "justify-center px-0",
        )}
        type="button"
        onClick={onOpenPalette}
        aria-label={t("palette.open")}
        title={t("palette.open")}
      >
        <Search size={15} className="shrink-0" aria-hidden="true" />
        <span className={cn("nav-search-label min-w-0 flex-1 truncate", iconOnly && "hidden")}>{t("palette.title")}</span>
        <kbd
          className={cn(
            "nav-search-kbd inline-flex h-[18px] min-w-[18px] items-center justify-center rounded-(--radius-sm) border border-border-subtle bg-secondary px-[5px] font-mono text-label leading-none text-faint",
            iconOnly && "hidden",
          )}
        >
          {PALETTE_SHORTCUT}
        </kbd>
      </button>

      <div className="nav-scroll flex min-h-0 flex-1 flex-col gap-4 overflow-x-hidden overflow-y-auto pb-2">
        {groups.map((group) => (
          <div className="nav-section flex flex-col gap-0.5" key={group.id}>
            <div
              className={cn(
                "nav-section-label px-2 pt-1 pb-2 text-label font-semibold tracking-[0.08em] text-faint uppercase",
                iconOnly && "hidden",
              )}
            >
              {t(group.labelKey)}
            </div>
            {group.items.map((item) => {
              const label = t(item.labelKey);
              // One answer for the link and for the glyph inside it. `isLegacyActive`
              // already matches a detail route under the entry and the pre-merge
              // addresses that redirect to it, which is everything NavLink's own
              // `isActive` would have added here.
              const active = isLegacyActive(item.to);
              return (
                <NavLink
                  key={item.to}
                  to={item.to}
                  // The rail is icons only below 1000px, where the label is in the
                  // accessibility tree but clipped out of sight (see styles/layout.css).
                  title={label}
                  onClick={onNavigate}
                  className={cn(
                    "nav-item group relative flex items-center gap-3 rounded-md text-base font-medium transition-colors outline-none focus-visible:ring-2 focus-visible:ring-ring",
                    iconOnly
                      ? narrowRail
                        ? "min-h-[40px] justify-center px-0"
                        : "min-h-[34px] justify-center px-0"
                      : "min-h-[34px] justify-start px-2",
                    // The selected entry is a tinted chip with a hairline ring rather
                    // than a solid fill: a saturated block at rail width competes
                    // with the page title for attention.
                    active
                      ? "nav-item-active bg-brand-soft text-brand shadow-[inset_0_0_0_1px_var(--accent-border)] hover:bg-brand-soft hover:text-brand"
                      : "text-muted-foreground hover:bg-accent hover:text-foreground",
                  )}
                >
                  <NavIcon
                    name={item.icon}
                    size={16}
                    className={cn("shrink-0 transition-colors", active ? "text-brand" : "text-faint group-hover:text-muted-foreground")}
                  />
                  <span className={cn("nav-item-label min-w-0 truncate", iconOnly && "sr-only")}>{label}</span>
                  {"badge" in item && item.badge === "events" && Number(eventSummary?.unread || 0) > 0 ? (
                    <span
                      className={cn(
                        "nav-item-badge ml-auto min-w-[18px] rounded-pill bg-accent px-[5px] text-center text-label font-semibold leading-4 text-muted-foreground",
                        iconOnly && "absolute top-0.5 right-0.5 m-0 px-[3px] text-xs leading-[13px]",
                      )}
                    >
                      {formatBadgeCount(eventSummary?.unread)}
                    </span>
                  ) : null}
                </NavLink>
              );
            })}
          </div>
        ))}
      </div>

      <div className="nav-account relative border-t border-border-subtle pt-2">
        {/* One row, not two: the build, the socket state and the repository
            link are three glyphs of the same kind and each is one line tall,
            so stacking them spent a whole extra row of the rail on an icon. */}
        <NavFooter about={about} status={realtime} iconOnly={iconOnly} />
        <AccountMenu
          user={user}
          onLogout={onLogout}
          compact={iconOnly}
          title={collapsed ? displayName(user) : undefined}
          className={cn("w-full", iconOnly && "justify-center p-0", narrowRail && "min-h-[40px]")}
        />
      </div>
    </nav>
  );
}

/**
 * The account button and the panel it opens, as one unit.
 *
 * The rail renders it with the user's name and role; the phone bar renders the
 * same unit as an avatar. One popover root wraps the button and the panel in
 * both: Radix portals the panel and positions it against the button, which is
 * what lets it hang over the page instead of being clamped to the rail's width,
 * and it hands focus back to the button on close, which only works when the two
 * share a root.
 */
export function AccountMenu({
  user,
  onLogout,
  compact = false,
  title,
  className,
}: {
  user: AuthUser | null;
  onLogout: () => void;
  /** Avatar only: no name, no role. */
  compact?: boolean;
  title?: string;
  className?: string;
}) {
  const { t } = useI18n();
  const [accountOpen, setAccountOpen] = useState(false);
  // The account button, as the place focus returns to after a form opened from
  // the panel closes. See PasswordDialog.
  const accountButtonRef = useRef<HTMLButtonElement>(null);
  const [passwordOpen, setPasswordOpen] = useState(false);
  return (
    <>
      <Popover open={accountOpen} onOpenChange={setAccountOpen}>
        <PopoverTrigger asChild>
          <button
            ref={accountButtonRef}
            className={cn(
              "account-trigger flex cursor-pointer items-center gap-2 rounded-md border border-transparent bg-transparent p-2 text-left transition-colors outline-none hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring",
              className,
            )}
            type="button"
            aria-label={t("account.openAccount")}
            title={title}
          >
            <span className="account-avatar grid size-[26px] flex-none place-items-center rounded-pill bg-accent text-label font-semibold text-muted-foreground">
              {initials(user)}
            </span>
            {compact ? null : (
              <span className="account-copy flex min-w-0 flex-col leading-[1.3]">
                <strong className="truncate text-sm font-medium text-foreground">{displayName(user)}</strong>
                <small className="truncate text-label text-faint">{user?.role || t("account.roleFallback")}</small>
              </span>
            )}
          </button>
        </PopoverTrigger>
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
    </>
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
 *
 * The icon-only rail is the one place the console accepts a target narrower than
 * 24px: three glyphs have 56px of content between them in a 72px column, and
 * the alternative is a footer that clips. Every other layout keeps them at 26px.
 */
function NavFooter({ about, status, iconOnly }: { about: About | null; status: string; iconOnly: boolean }) {
  const { t } = useI18n();
  const version = String(about?.version || "").trim();
  // One geometry for all three, so the row's flex centring is what lines them
  // up rather than three heights that happen to agree.
  const glyph = iconOnly ? "h-[26px] w-[18px] justify-center p-0" : "";
  return (
    <div className={cn("nav-footer flex h-[30px] items-center justify-between gap-1 px-2 pb-0", iconOnly && "justify-center gap-0 px-0")}>
      <NavLink
        to="/about"
        className={cn(
          "nav-version flex min-w-0 items-center gap-1.5 rounded-sm px-1.5 py-[3px] text-label text-faint transition-colors outline-none hover:bg-accent hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring",
          glyph,
        )}
        title={version ? `${t("about.title")} · ${version}` : t("about.title")}
        aria-label={t("about.openAbout")}
      >
        <Info size={14} className="shrink-0" aria-hidden="true" />
        <span className={cn("nav-version-label truncate", iconOnly && "hidden")}>{version || t("about.versionUnknown")}</span>
      </NavLink>
      <div className={cn("nav-footer-meta flex flex-none items-center gap-0.5", iconOnly && "gap-0")}>
        <RealtimeIndicator status={status} iconOnly={iconOnly} />
        {about?.repository ? (
          <a
            className={cn(
              "nav-github grid size-[26px] flex-none place-items-center rounded-sm text-faint transition-colors outline-none hover:bg-accent hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring",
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
const REALTIME_GLYPHS: Record<string, { Icon: LucideIcon; key: string }> = {
  [RealtimeStatus.CONNECTED]: { Icon: Radio, key: "realtime.connected" },
  [RealtimeStatus.CONNECTING]: { Icon: LoaderCircle, key: "realtime.connecting" },
  [RealtimeStatus.RETRYING]: { Icon: WifiOff, key: "realtime.retrying" },
};

// What a status the map does not know is drawn as. It is a separate constant
// rather than another lookup into the same record: under
// `noUncheckedIndexedAccess` a second lookup is still possibly `undefined`.
const FALLBACK_GLYPH: { Icon: LucideIcon; key: string } = { Icon: LoaderCircle, key: "realtime.connecting" };

// The colour carries the state at a glance - live, working on it, or away - and
// the glyph differs too, so the three states are not one icon in three hues for
// a reader who cannot tell them apart.
const REALTIME_TONES: Record<string, string> = {
  [RealtimeStatus.CONNECTED]: "text-success",
  [RealtimeStatus.CONNECTING]: "text-faint",
  [RealtimeStatus.RETRYING]: "text-warning",
};

// A status, not a control: the glyph is the state, the tooltip is the sentence,
// and `aria-live` announces a reconnect to a reader who is not looking at it.
// Rail space is the scarce thing here, so the indicator is one icon wide at
// every width and the word lives in the tooltip rather than beside it.
//
// The tooltip is the native `title` rather than the Tooltip primitive on purpose:
// it is the one place the rail states a fact rather than naming a control, and a
// status that already announces itself through a live region does not need a
// second, focusable surface to say the same sentence.
function RealtimeIndicator({ status, iconOnly }: { status: string; iconOnly: boolean }) {
  const { t } = useI18n();
  const glyph = REALTIME_GLYPHS[status] ?? FALLBACK_GLYPH;
  const label = t(glyph.key);
  const Icon = glyph.Icon;
  return (
    <span
      className={cn("realtime-indicator grid size-[26px] flex-none place-items-center rounded-sm", iconOnly && "h-[26px] w-[18px]")}
      role="status"
      aria-live="polite"
      data-status={status}
      title={label}
      aria-label={label}
    >
      <Icon
        size={15}
        className={cn("shrink-0", REALTIME_TONES[status] ?? "text-faint", status === RealtimeStatus.CONNECTING && "animate-spin")}
        aria-hidden="true"
      />
    </span>
  );
}

// One row of the account panel. Utilities rather than a legacy class so the row
// and the radio items above it hover the same way.
const PANEL_ACTION =
  "flex w-full cursor-pointer appearance-none items-center gap-3 rounded-md border-0 bg-transparent px-2 py-2 font-sans text-sm text-muted-foreground outline-none hover:bg-accent hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring";

export function AccountPanel({ user, onLogout, onPassword }: { user: AuthUser | null; onLogout: () => void; onPassword: () => void }) {
  const { t } = useI18n();
  return (
    <PopoverContent side="top" align="start" sideOffset={10} aria-label={t("account.openAccount")} className="w-[272px]">
      <div className="flex min-w-0 items-center gap-3 px-2 py-1.5">
        <span className="account-avatar grid size-[34px] flex-none place-items-center rounded-pill bg-accent text-sm font-semibold text-muted-foreground">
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
      <p className="px-2 pt-1 pb-1 font-sans text-label font-medium text-faint">{t("preferences.theme")}</p>
      <ThemePicker />
      <Separator className="my-1.5" />
      <p className="px-2 pt-1 pb-1 font-sans text-label font-medium text-faint">{t("preferences.language")}</p>
      <LanguagePicker />
      <Separator className="my-1.5" />
      <button className={PANEL_ACTION} type="button" onClick={onPassword}>
        <Lock size={15} aria-hidden="true" />
        <span>{t("account.changePassword")}</span>
      </button>
      <button className={cn(PANEL_ACTION, "text-danger hover:text-danger")} type="button" onClick={onLogout}>
        <LogOut size={15} aria-hidden="true" />
        <span>{t("account.signOut")}</span>
      </button>
    </PopoverContent>
  );
}

// The glyph for a theme preference. `system` is the display itself rather than
// a third colour, because that is what the option means: follow the machine.
const THEME_ICONS: Record<string, LucideIcon> = { system: Monitor, dark: Moon, light: Sun };

function ThemePicker() {
  const { t } = useI18n();
  const [theme, setTheme] = useState<ThemePreference>(() => currentTheme());

  useEffect(() => {
    applyTheme(theme);
  }, [theme]);

  return (
    <SegmentedControl
      className="w-full"
      value={theme}
      aria-label={t("preferences.theme")}
      onValueChange={(next) => {
        const preference = next as ThemePreference;
        window.localStorage.setItem(THEME_KEY, preference);
        setTheme(preference);
      }}
    >
      {themeOptions.map((option) => {
        const Icon = THEME_ICONS[option.value] ?? Sun;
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
    <SegmentedControl className="w-full" value={language} aria-label={t("preferences.language")} onValueChange={setLanguage}>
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

function PasswordDialog({ onClose, returnFocusTo }: { onClose: () => void; returnFocusTo: React.RefObject<HTMLButtonElement | null> }) {
  const { t } = useI18n();
  const { changePassword } = useAuth();
  const [currentPassword, setCurrentPassword] = useState("");
  const [newPassword, setNewPassword] = useState("");
  const change = useWriteMutation({
    mutationFn: ({ current_password, new_password }: PasswordChangeInput) => changePassword(current_password, new_password),
    inputSchema: passwordChangeInputSchema,
    success: "password.updated",
    error: "password.failed",
    onSuccess: () => {
      setCurrentPassword("");
      setNewPassword("");
    },
  });

  const submit = (event: MouseEvent<HTMLButtonElement> | React.FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    change.mutate({ current_password: currentPassword, new_password: newPassword });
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
              <p className="eyebrow">{t("password.eyebrow")}</p>
              <DialogTitle id="password-title">{t("password.title")}</DialogTitle>
            </div>
            <DialogClose asChild>
              <Button variant="default" size="icon" type="button" aria-label={t("common.close")}>
                <X size={14} aria-hidden="true" />
              </Button>
            </DialogClose>
          </DialogHeader>
          <label
            htmlFor="password-current"
            className="mb-3 flex flex-col gap-1.5 text-label font-medium tracking-[0.04em] text-faint uppercase"
          >
            {t("password.current")}
            <Input
              id="password-current"
              type="password"
              autoComplete="current-password"
              value={currentPassword}
              onChange={(event) => setCurrentPassword(event.target.value)}
            />
          </label>
          <label
            htmlFor="password-next"
            className="mb-3 flex flex-col gap-1.5 text-label font-medium tracking-[0.04em] text-faint uppercase"
          >
            {t("password.next")}
            <Input
              id="password-next"
              type="password"
              autoComplete="new-password"
              value={newPassword}
              onChange={(event) => setNewPassword(event.target.value)}
            />
          </label>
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

function displayName(user: AuthUser | null) {
  return user?.username || "Monitor user";
}

function initials(user: AuthUser | null) {
  return displayName(user).slice(0, 2).toUpperCase();
}

function formatBadgeCount(value: unknown) {
  const count = Number(value || 0);
  return count > 99 ? "99+" : String(count);
}
