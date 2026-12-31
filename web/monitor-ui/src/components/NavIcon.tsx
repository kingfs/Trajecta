import {
  Activity,
  Bell,
  Info,
  Languages,
  LayoutGrid,
  Lock,
  LogOut,
  type LucideIcon,
  Package,
  PanelLeft,
  Play,
  Plug,
  Puzzle,
  Radio,
  RefreshCw,
  Route,
  Settings,
  Shield,
  SunMoon,
  Terminal,
} from "lucide-react";
import { cn } from "@/lib/utils";

/*
 * The rail's destination glyphs, in one map.
 *
 * The quick-navigation palette renders the same destinations, so the map lives
 * here rather than inside PrimaryNav: two lists of icons would be two things to
 * keep in step, and the palette is exactly the surface where a mismatched glyph
 * is most visible - the reader is searching by name, not by position.
 *
 * `satisfies` rather than a `Record<string, LucideIcon>` annotation: the keys
 * stay literal, so a name that is not in the map is a type error at the call
 * site instead of a silent `undefined` at runtime.
 */
export const NAV_ICONS = {
  sidebar: PanelLeft,
  grid: LayoutGrid,
  play: Play,
  bell: Bell,
  activity: Activity,
  shield: Shield,
  route: Route,
  box: Package,
  plug: Plug,
  puzzle: Puzzle,
  radio: Radio,
  terminal: Terminal,
  lock: Lock,
  logout: LogOut,
  settings: Settings,
  info: Info,
  refresh: RefreshCw,
  theme: SunMoon,
  language: Languages,
} satisfies Record<string, LucideIcon>;

export type NavIconName = keyof typeof NAV_ICONS;

/*
 * The sidebar toggle is the one case that needs a decision rather than a
 * lookup: lucide draws a single PanelLeft whose chevron always points right, so
 * the expanded rail and the collapsed rail would look identical. The two states
 * are mirrored with a horizontal flip, which is what the hand-drawn pair did.
 *
 * `name` is a plain string because it comes from lib/nav.js, which is still
 * JavaScript and cannot be checked against this map; the missing-glyph case is
 * therefore handled here rather than by the compiler.
 */
export function NavIcon({ name, size = 15, className }: { name: string; size?: number; className?: string }) {
  if (name === "sidebar-collapse") {
    return <PanelLeft size={size} className={cn("-scale-x-100", className)} aria-hidden="true" />;
  }
  const Icon = NAV_ICONS[name as NavIconName];
  if (!Icon) {
    return null;
  }
  return <Icon size={size} className={className} aria-hidden="true" />;
}
