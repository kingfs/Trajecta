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
 */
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

export function Topbar({ onOpenPalette, className }) {
  const { t } = useI18n();
  const trail = useBreadcrumb();
  const status = useRealtimeStatus();
  const [theme, setTheme] = useState(() => currentTheme());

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
      className={cn(
        "app-topbar sticky top-0 z-[25] col-start-2 row-start-1 flex h-14 items-center gap-3 border-b border-border-subtle bg-[var(--chrome-bg)] px-6 backdrop-blur-md",
        className,
      )}
    >
      <nav aria-label={t("nav.primary")} className="flex min-w-0 flex-1 items-center gap-1 text-sm">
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
          className={cn("mr-1 inline-flex items-center gap-1.5 rounded-pill border border-border-subtle px-2 py-1 text-label", state.tone)}
        >
          <StatusIcon size={12} aria-hidden="true" />
          <span className="hidden sm:inline">{t(state.key)}</span>
        </span>
        <button
          type="button"
          onClick={onOpenPalette}
          aria-label={t("palette.open")}
          title={t("palette.open")}
          className="cursor-pointer rounded-md p-1.5 text-muted-foreground transition-colors hover:bg-accent hover:text-foreground"
        >
          <Search size={15} aria-hidden="true" />
        </button>
        <button
          type="button"
          onClick={() => applyTheme(resolved === "dark" ? "light" : "dark")}
          aria-label={resolved === "dark" ? t("topbar.toLight") : t("topbar.toDark")}
          title={resolved === "dark" ? t("topbar.toLight") : t("topbar.toDark")}
          className="cursor-pointer rounded-md p-1.5 text-muted-foreground transition-colors hover:bg-accent hover:text-foreground"
        >
          {resolved === "dark" ? <Sun size={15} aria-hidden="true" /> : <Moon size={15} aria-hidden="true" />}
        </button>
      </div>
    </header>
  );
}
