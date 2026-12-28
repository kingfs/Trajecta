import { Menu, Search } from "lucide-react";
import { type ReactNode, useEffect, useRef, useState } from "react";
import { useLocation } from "react-router-dom";
import { CommandPalette } from "@/components/CommandPalette";
import { PageLoadingMask } from "@/components/common/LoadingOverlay";
import { AccountMenu, PrimaryNav } from "@/components/PrimaryNav";
import { ConfirmDialogProvider } from "@/components/patterns/confirm-dialog";
import { RefetchIndicator } from "@/components/patterns/refetch-indicator";
import { Button } from "@/components/ui/button";
import { Sheet, SheetContent } from "@/components/ui/sheet";
import { TooltipProvider } from "@/components/ui/tooltip";
import { useMediaQuery } from "@/hooks/useMediaQuery";
import { useAuth } from "@/lib/auth";
import { useI18n } from "@/lib/i18n";
import { rememberList } from "@/lib/origin";
import { cn } from "@/lib/utils";

const SIDEBAR_COLLAPSED_KEY = "trajecta.monitor.sidebar.collapsed";
// A route that is a record rather than a list. A model name may contain a
// slash, so every `/models/...` path with a second segment is a detail.
const DETAIL_PATH = /^\/(?:traces|sessions|channels|upstreams)\/[^/]+|^\/models\/.+/;

// Below this width there is no rail: the destinations move into a drawer and
// the content column gets the whole viewport. It is the width at which the
// legacy sheet used to squeeze the rail to 64px, which is not a rail any more.
const PHONE_QUERY = "(max-width: 719px)";
const PHONE_BAR_HEIGHT = 44;

/**
 * The frame every page renders in: the rail, the content column, the command
 * palette and the three app-level providers a page's components may reach for
 * (tooltips, confirmations, the refetch line).
 *
 * On a phone the rail is not rendered at all and a slim bar with a menu button
 * takes its place; the same `PrimaryNav` renders inside a Sheet. The rail's
 * collapse flag is meaningless there, so it is neither read nor written.
 */
export function AppShell({ children }: { children: ReactNode }) {
  const { t } = useI18n();
  const location = useLocation();
  const { user, logout } = useAuth();
  const isPhone = useMediaQuery(PHONE_QUERY);
  const [collapsed, setCollapsed] = useState(() => window.localStorage.getItem(SIDEBAR_COLLAPSED_KEY) === "true");
  const [paletteOpen, setPaletteOpen] = useState(false);
  const [drawerOpen, setDrawerOpen] = useState(false);
  const mainRef = useRef<HTMLElement>(null);
  // The first render is not a navigation: focusing the content then would drop a
  // focus ring on the page before the reader has done anything.
  const navigated = useRef(false);

  useEffect(() => {
    if (isPhone) {
      return;
    }
    window.localStorage.setItem(SIDEBAR_COLLAPSED_KEY, collapsed ? "true" : "false");
  }, [collapsed, isPhone]);

  // The list a detail page returns to. A detail route is not a list, so it does
  // not overwrite the record: a reader who walks trace -> upstream call -> trace
  // still goes back to the filtered list they started from.
  useEffect(() => {
    if (!DETAIL_PATH.test(location.pathname)) {
      rememberList(`${location.pathname}${location.search}`);
    }
  }, [location]);

  // The shortcut is global on purpose: a reader can be anywhere in the console
  // and does not have to find the rail control first. Typing Cmd/Ctrl+K into a
  // field is still the palette, which is what every editor and browser does.
  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === "k") {
        event.preventDefault();
        setPaletteOpen((open) => !open);
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, []);

  // A route change is a new page, and a single-page app never tells a screen
  // reader that. Moving focus to the content is what turns "the router swapped
  // the DOM" into "a new page is here", and it is the same element the skip
  // link targets.
  // biome-ignore lint/correctness/useExhaustiveDependencies: the pathname is the trigger; the effect itself reads only refs
  useEffect(() => {
    if (!navigated.current) {
      navigated.current = true;
      return;
    }
    mainRef.current?.focus({ preventScroll: false });
  }, [location.pathname]);

  // A sticky header covers the top of the viewport, which is exactly where the
  // browser parks a control it scrolls into view when focus travels upwards -
  // the case WCAG 2.2 calls "focus not obscured". `scroll-padding-top` on the
  // scrolling element is the standard fix, and it has to be measured rather than
  // guessed: a list page keeps a one-line header while a trace detail page keeps
  // a title block, its actions and a tab strip, and either grows taller when the
  // text wraps. The content column is what gets observed, not the header, so a
  // page that renders its chrome after its first response is measured too.
  //
  // A page may pin more than its header: the trace detail page pins its tab strip
  // under the title block, because landing on the newest turn of a long
  // conversation scrolls the tabs out of reach. Every element marked
  // `data-sticky-chrome` is measured into the same total, and is handed the
  // offset it pins at - in DOM order, under the header and then under each other
  // - through `--sticky-offset`.
  // biome-ignore lint/correctness/useExhaustiveDependencies: the pathname is the trigger; the effect itself reads only refs
  useEffect(() => {
    const main = mainRef.current;
    if (!main) {
      return undefined;
    }
    const root = document.documentElement;
    let frame = 0;
    let pinned: HTMLElement[] = [];
    const apply = () => {
      frame = 0;
      const head = main.querySelector<HTMLElement>(".page-header, .topbar");
      // The phone bar is sticky too, so everything below it starts lower.
      let offset = (isPhone ? PHONE_BAR_HEIGHT : 0) + (head ? Math.ceil(head.getBoundingClientRect().height) : 0);
      const extras = Array.from(main.querySelectorAll<HTMLElement>("[data-sticky-chrome]"));
      for (const element of extras) {
        element.style.setProperty("--sticky-offset", `${offset}px`);
        offset += Math.ceil(element.getBoundingClientRect().height);
      }
      pinned = extras;
      root.style.setProperty("--sticky-chrome-h", `${offset}px`);
    };
    const schedule = () => {
      if (frame) {
        return;
      }
      frame = window.requestAnimationFrame(apply);
    };
    schedule();
    const observer = new ResizeObserver(schedule);
    observer.observe(main);
    return () => {
      if (frame) {
        window.cancelAnimationFrame(frame);
      }
      observer.disconnect();
      for (const element of pinned) {
        element.style.removeProperty("--sticky-offset");
      }
      root.style.removeProperty("--sticky-chrome-h");
    };
  }, [isPhone, location.pathname]);

  const openPalette = () => {
    setDrawerOpen(false);
    setPaletteOpen(true);
  };

  return (
    <TooltipProvider>
      <ConfirmDialogProvider>
        {/* `--sticky-top` belongs to the shell, not to the bar: the sticky page
            header is a sibling of the bar, so a variable written on the bar
            never reaches it. The bar's height is zero on a desktop, which is
            what makes the same `top-[var(--sticky-top,0px)]` correct there. */}
        <div
          className={cn(
            "app-shell grid min-h-screen bg-background text-foreground",
            isPhone
              ? "app-shell-phone grid-cols-1"
              : collapsed
                ? "app-shell-collapsed grid-cols-[var(--sidebar-width-collapsed)_minmax(0,1fr)]"
                : "grid-cols-[var(--sidebar-width)_minmax(0,1fr)]",
          )}
          style={{ ["--sticky-top" as string]: isPhone ? `${PHONE_BAR_HEIGHT}px` : "0px" }}
        >
          {/* First in the document on purpose: nine destinations and an account menu
              sit above the content on every page. */}
          <a
            className="skip-link absolute top-2 left-2 z-[100] rounded-md border border-brand-border bg-card px-4 py-2 text-sm font-medium text-foreground shadow-md"
            href="#main-content"
          >
            {t("nav.skipToContent")}
          </a>
          {isPhone ? null : (
            <aside className="app-sidebar sticky top-0 h-[100dvh] overflow-hidden border-r border-border-subtle bg-[var(--rail-bg)] p-2.5">
              <PrimaryNav
                user={user}
                onLogout={() => void logout()}
                collapsed={collapsed}
                onToggleCollapsed={() => setCollapsed((value) => !value)}
                onOpenPalette={openPalette}
              />
            </aside>
          )}
          <main className="app-main w-full min-w-0 outline-none" id="main-content" ref={mainRef} tabIndex={-1}>
            {isPhone ? <PhoneBar onOpenDrawer={() => setDrawerOpen(true)} onOpenPalette={openPalette} /> : null}
            {children}
            <PageLoadingMask />
          </main>
          <CommandPalette open={paletteOpen} onOpenChange={setPaletteOpen} user={user} />
          <RefetchIndicator />
        </div>
        {isPhone ? (
          <Sheet open={drawerOpen} onOpenChange={setDrawerOpen}>
            <SheetContent side="left" aria-label={t("nav.primary")} className="w-[min(280px,85vw)] gap-2 p-3">
              <PrimaryNav
                variant="drawer"
                user={user}
                onLogout={() => void logout()}
                onOpenPalette={openPalette}
                onNavigate={() => setDrawerOpen(false)}
              />
            </SheetContent>
          </Sheet>
        ) : null}
      </ConfirmDialogProvider>
    </TooltipProvider>
  );
}

// The phone's only chrome: the drawer trigger, the brand, and the two rail
// controls a reader reaches for from anywhere - quick navigation and the
// account panel. It is sticky because the rail was always there, and a reader
// who has scrolled into a long trace should not have to scroll back to the top
// to change page.
function PhoneBar({ onOpenDrawer, onOpenPalette }: { onOpenDrawer: () => void; onOpenPalette: () => void }) {
  const { t } = useI18n();
  const { user, logout } = useAuth();
  return (
    <div className="sticky top-0 z-30 flex h-11 items-center gap-2 border-b border-border-subtle bg-background/90 px-3 backdrop-blur-md">
      {/* The destinations live in the drawer, which is not in the document until
          it opens, so the bar carries the landmark: without it a phone page has
          no navigation region at all for a screen reader to find. */}
      <nav aria-label={t("nav.primary")}>
        <Button variant="default" size="icon" onClick={onOpenDrawer} aria-label={t("nav.primary")}>
          <Menu className="size-4" aria-hidden="true" />
        </Button>
      </nav>
      <span
        className="nav-brand-mark grid size-6 flex-none place-items-center rounded-[8px] bg-[linear-gradient(150deg,color-mix(in_srgb,var(--accent-solid)_78%,white),var(--accent-solid))] text-label font-semibold text-primary-foreground"
        aria-hidden="true"
      >
        T
      </span>
      <strong className="font-mono text-sm font-semibold text-foreground">Trajecta</strong>
      <div className="ml-auto flex items-center gap-1">
        <Button variant="default" size="icon" onClick={onOpenPalette} aria-label={t("palette.open")}>
          <Search className="size-4" aria-hidden="true" />
        </Button>
        <AccountMenu user={user} onLogout={() => void logout()} compact className="p-1" />
      </div>
    </div>
  );
}
