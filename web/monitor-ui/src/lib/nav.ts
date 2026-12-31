import type { JSONPayload } from "./api";
/*
 * The navigation model, in one place.
 *
 * It used to live inside PrimaryNav, which was fine while the rail was the only
 * thing that rendered it. The page header no longer names the group a page
 * belongs to, so the rail is again the only renderer; the declaration stays
 * here as the single source of the navigation model. 实时 is an addition, not
 * a replacement: 总览 remains the default landing page and its bookmark keeps
 * working, while 实时 is the place to watch traffic as it lands.
 *
 * The grouping is by what the operator is doing, not by which table the data
 * comes from: 总览 answers "what is happening now", 流量 "what already happened",
 * 质量 "is it safe and parsed", 配置 "what is it pointed at", 系统 "is the machine
 * healthy". Destinations that share a page live behind its tab strip, and 路由
 * is a standalone entry with its own 策略/限流/检查器 tabs. Requests, Sessions and
 * Projects stay tabs of 流量; they are not extra rail entries. There are no
 * separate entries for /sessions or /projects.
 * The last item is 关于: it is drawn in the 系统 group because that is where a
 * reader looks for "which build is this", but unlike 系统 itself it carries
 * nothing an admin has to guard.
 */
export const NAV_GROUPS = [
  {
    id: "overview",
    labelKey: "nav.group.overview",
    items: [
      { to: "/overview", labelKey: "nav.overview", icon: "grid" },
      // 实时 keeps its URL; it is the "watch it land" face of the overview.
      { to: "/live", labelKey: "live.title", icon: "radio" },
      // 调试台 sends one real request through the proxy and links to its trace.
      { to: "/playground", labelKey: "nav.playground", icon: "play" },
    ],
  },
  {
    id: "traces",
    labelKey: "nav.group.traces",
    items: [
      { to: "/traces", labelKey: "nav.traffic", icon: "activity" },
      // Requests, Sessions and Projects are tabs of the traffic page; their old
      // addresses redirect, and /requests still lights up this entry.
    ],
  },
  {
    id: "quality",
    labelKey: "nav.group.quality",
    items: [
      { to: "/audit", labelKey: "nav.quality", icon: "shield" },
      { to: "/events", labelKey: "nav.events", icon: "bell", badge: "events" },
    ],
  },
  {
    id: "configure",
    labelKey: "nav.group.configure",
    items: [
      // /channels is the canonical address. /providers is only a redirect kept
      // for bookmarks, listed as a legacy path so the entry keeps lighting up
      // while the redirect is in flight and the palette never offers a dead
      // destination.
      { to: "/channels", labelKey: "nav.providers", icon: "plug", legacyPaths: ["/providers"] },
      { to: "/models", labelKey: "nav.models", icon: "box" },
      // Routing is its own destination again: the strategy, limits and dry-run
      // inspector panels live behind its tab strip instead of inside collapsed
      // cards on the channel page.
      { to: "/routing", labelKey: "nav.routing", icon: "route", legacyPaths: [] },
      // Channel plugins gate the official provider catalog. The page is
      // admin-only like the other configuration switches it resembles.
      { to: "/plugins", labelKey: "nav.plugins", icon: "puzzle", adminOnly: true },
      { to: "/connect", labelKey: "nav.access", icon: "terminal" },
    ],
  },
  {
    id: "system",
    labelKey: "nav.group.system",
    items: [
      { to: "/system", labelKey: "nav.system", icon: "settings", adminOnly: true },
      // The About page sits beside the system page but is not part of it: it
      // reports the build rather than the machine, so it draws no admin-only
      // data and every signed-in role may open it.
      { to: "/about", labelKey: "nav.about", icon: "info" },
    ],
  },
];

// The system page exposes process internals, database statistics and (when the
// slow-query collector is armed) statement text, so the API behind it is
// admin-only. The entry follows the same rule: an admin sees it, and so does
// the "local" pseudo-user of a Monitor running without auth, which is the only
// deployment whose API answers without a role.
export function canOpenSystemPage(user: JSONPayload) {
  const role = String(user?.role || "")
    .trim()
    .toLowerCase();
  return role === "admin" || role === "local";
}

export function navGroups(user: JSONPayload) {
  const systemAllowed = canOpenSystemPage(user);
  return NAV_GROUPS.map((group) => ({
    ...group,
    items: group.items.filter((item: JSONPayload) => !item.adminOnly || systemAllowed),
  })).filter((group) => group.items.length > 0);
}

/*
 * The pre-relocation addresses of entries that now live elsewhere: /requests,
 * /sessions, /analysis and /tokens are old addresses of merged tabs, and
 * /providers is the old address of the channel page. They redirect, but a
 * redirect still has to light up the entry it lands on while it is in flight.
 *
 * /routing is deliberately not in this list any more: it is a destination of
 * its own, so it lights up the routing entry rather than the channel entry.
 */
const LEGACY_ACTIVE_PATHS = {
  "/traces": ["/requests", "/sessions"],
  "/audit": ["/analysis"],
  "/connect": ["/tokens"],
  "/channels": ["/providers"],
};

function pathMatches(path: JSONPayload, prefix: JSONPayload) {
  return path === prefix || path.startsWith(`${prefix}/`);
}

export function isLegacyActive(to: JSONPayload) {
  if (typeof window === "undefined") {
    return false;
  }
  const current = window.location.pathname;
  // Detail routes hang off a list page (/traces/:id belongs to 流量,
  // /channels/:id belongs to 渠道) and are matched by the same prefix rule.
  if (pathMatches(current, to)) {
    return true;
  }
  const aliases: Record<string, string[]> = LEGACY_ACTIVE_PATHS;
  return (aliases[to] || []).some((alias: string) => pathMatches(current, alias));
}
