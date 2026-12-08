import React, { useEffect, useState } from "react";
import { Link, useLocation } from "react-router-dom";
import { ChevronRight, Moon, Radio, Search, Sun, Wifi, WifiOff } from "lucide-react";
import { useI18n } from "../lib/i18n";
import { useRealtimeStatus } from "../hooks/useRealtimeStatus";
import { RealtimeStatus } from "../lib/realtime";
import { applyTheme, currentTheme, resolveTheme, THEME_EVENT } from "../lib/theme";
import { isLegacyActive, navGroups } from "../lib/nav";
import { cn } from "../lib/utils";

/*
 * The global bar.
 *
 * The rail answers "where can I go"; the bar answers "where am I, and is the
 * machine live". It is the one piece of chrome that is the same on every route,
 * so the breadcrumb, the socket state and the quick theme switch live here
 * rather than being repeated by each page header.
 *
 * The quick-jump control belongs here too, not in the rail: it is a command on
 * the whole console rather than a destination, and the rail is a list of
 * destinations. `⌘K` is drawn beside it because the shortcut is the reason the
 * button is one glyph wide.
 */
const PALETTE_SHORTCUT = typeof navigator !== "undefined" && /Mac|iPhone|iPad/.test(navigator.platform) ? "⌘K" : "Ctrl K";

const STATUS = {
  [RealtimeStatus.CONNECTED]: { tone: "text-success", Icon: Wifi, key: "topbar.connected" },
  [RealtimeStatus.CONNECTING]: { tone: "text-warning", Icon: Radio, key: "topbar.connecting" },
  [RealtimeStatus.RETRYING]: { tone: "text-danger", Icon: WifiOff, key: "topbar.retrying" },
};

function useBreadcrumb() {
  const { t } = useI18n();
  const location = useLocation();
  return React.useMemo(() => {
    const path = location.pathname;
    const groups = navGroups({ role: "admin" });
    const all = groups.flatMap((group) => group.items.map((item) => ({ ...item, group: group.labelKey })));
    const match = all.find((item) => path === item.to || path.startsWith(`${item.to}/`) || isLegacyActive(item.to));
    if (!match) {
      return [{ label: t("topbar.detail"), to: "" }];
    }
    const trail = [{ label: t(match.group), to: "" }, { label: t(match.labelKey), to: match.to }];
    if (path !== match.to && !isLegacyActive(match.to)) {
      trail.push({ label: t("topbar.detail"), to: "" });
    }
    return trail;
  }, [location.pathname, t]);
}

// One square icon button: the palette hint and the theme switch are the same
// control at different widths, so they share one box.
const BAR_BUTTON =
  "inline-flex h-8 cursor-pointer items-center gap-1.5 rounded-md px-1.5 text-muted-foreground transition-colors outline-none hover:bg-accent hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring";

export function Topbar({ className, onOpenPalette }) {
  const { t } = useI18n();
  const trail = useBreadcrumb();
  const status = useRealtimeStatus();
  const [theme, setTheme] = useState(() => currentTheme());
  // A toggle paints the new state but says nothing: the label describes the
  // action ("switch to light"), not what the console now is. This is the one
  // word that closes that gap, and it stays empty until the reader acts so the
  // page does not announce its theme on load.
  const [announcement, setAnnouncement] = useState("");

  useEffect(() => {
    const onChange = (event) => setTheme(event.detail);
    window.addEventListener(THEME_EVENT, onChange);
    return () => window.removeEventListener(THEME_EVENT, onChange);
  }, []);

  const resolved = resolveTheme(theme);
  const state = STATUS[status] || STATUS[RealtimeStatus.CONNECTING];
  const StatusIcon = state.Icon;

  return (
    <header
      data-app-topbar=""
      className={cn(
        "sticky top-0 z-[25] col-start-2 row-start-1 flex h-14 items-center gap-3 border-b border-border-subtle bg-[var(--chrome-bg)] px-6 backdrop-blur-md",
        className,
      )}
    >
      <nav aria-label={t("topbar.breadcrumb")} className="flex min-w-0 flex-1 items-center gap-1 text-sm">
        {trail.map((crumb, index) => (
          <React.Fragment key={`${crumb.label}-${index}`}>
            {index > 0 ? <ChevronRight size={13} aria-hidden="true" className="shrink-0 text-faint" /> : null}
            {crumb.to ? (
              <Link to={crumb.to} className="truncate text-muted-foreground transition-colors hover:text-foreground">
                {crumb.label}
              </Link>
            ) : (
              <span className="truncate font-medium text-foreground">{crumb.label}</span>
            )}
          </React.Fragment>
        ))}
      </nav>

      <div className="flex shrink-0 items-center gap-1">
        <span
          title={t(state.key)}
          role="status"
          aria-label={t(state.key)}
          className={cn("mr-1 inline-flex items-center gap-1.5 rounded-pill border border-border-subtle px-2 py-1 text-label", state.tone)}
        >
          <StatusIcon size={12} aria-hidden="true" className={status === RealtimeStatus.CONNECTING ? "animate-spin" : undefined} />
          <span className="hidden sm:inline">{t(state.key)}</span>
        </span>
        <button
          type="button"
          onClick={onOpenPalette}
          aria-label={t("palette.open")}
          title={t("palette.open")}
          className={BAR_BUTTON}
        >
          <Search size={15} aria-hidden="true" />
          <kbd className="hidden min-w-[18px] items-center justify-center rounded-[5px] border border-border-subtle bg-secondary px-1.5 font-mono text-[10px] leading-[18px] text-faint md:inline-flex">
            {PALETTE_SHORTCUT}
          </kbd>
        </button>
        <button
          type="button"
          onClick={() => {
            const next = resolved === "dark" ? "light" : "dark";
            applyTheme(next);
            setAnnouncement(t(`theme.${next}`));
          }}
          aria-label={resolved === "dark" ? t("topbar.toLight") : t("topbar.toDark")}
          title={resolved === "dark" ? t("topbar.toLight") : t("topbar.toDark")}
          className={BAR_BUTTON}
        >
          {resolved === "dark" ? <Sun size={15} aria-hidden="true" /> : <Moon size={15} aria-hidden="true" />}
        </button>
        <span className="sr-only" aria-live="polite">
          {announcement}
        </span>
      </div>
    </header>
  );
}
