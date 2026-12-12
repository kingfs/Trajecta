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
 * comes from: 监控 answers "what is happening", 配置 answers "what is it pointed
 * at", 系统 answers "is the machine healthy". Pages that used to be separate
 * destinations now live behind the tab strip of one of these entries, which is
 * why the list is ten items. 路由 was the last standalone page to fold in: its
 * settings and dry-run inspector are now the channel page's advanced cards, and
 * the alias table moved to 模型, so the rail has no routing entry left to draw.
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
    ],
  },
  {
    id: "traces",
    labelKey: "nav.group.traces",
    items: [
      { to: "/traces", labelKey: "nav.traffic", icon: "activity" },
      // Sessions and Projects are tabs of the traffic page; the addresses are
      // redirects so an old bookmark (and the palette) still lands on the tab.
      { to: "/sessions", labelKey: "nav.sessions", icon: "activity", legacyPaths: ["/requests"] },
      { to: "/projects", labelKey: "nav.projects", icon: "grid", legacyPaths: [] },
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
      { to: "/channels", labelKey: "nav.providers", icon: "plug", legacyPaths: ["/providers", "/routing"] },
      { to: "/models", labelKey: "nav.models", icon: "box" },
      { to: "/routing", labelKey: "nav.routing", icon: "route", legacyPaths: [] },
      { to: "/plugins", labelKey: "nav.plugins", icon: "puzzle", adminOnly: true },
      { to: "/connect", labelKey: "nav.access", icon: "terminal" },
    ],
  },
  {
    id: "system",
    labelKey: "nav.group.system",
    items: [
      { to: "/system", labelKey: "nav.system", icon: "settings", adminOnly: true },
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
 * /providers and /routing are the old addresses of the channel page. They
 * redirect, but a redirect still has to light up the entry it lands on while it
 * is in flight.
 */
const LEGACY_ACTIVE_PATHS = {
  "/traces": ["/requests", "/sessions"],
  "/audit": ["/analysis"],
  "/connect": ["/tokens"],
  "/channels": ["/providers", "/routing"],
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
