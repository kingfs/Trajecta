import React, { useEffect, useMemo, useRef, useState } from "react";
import { useNavigate } from "react-router-dom";
import { useQueryClient } from "@tanstack/react-query";
import { Search } from "lucide-react";
import { Dialog, DialogContent, DialogDescription, DialogTitle } from "./ui/dialog";
import { NavIcon } from "./NavIcon";
import { navGroups } from "../lib/nav";
import { useI18n } from "../lib/i18n";
import { applyTheme, currentTheme, THEME_KEY } from "../lib/theme";
import { useJSON } from "../hooks/useJSON";
import { apiPaths, apiURL } from "../lib/api";
import { buildTraceLink } from "../lib/monitor";
import { cn } from "../lib/utils";

/*
 * The palette's three fixed pieces of chrome, as utilities.
 *
 * A row is a 34px line whose selected state follows `aria-selected` rather than
 * a second class: the attribute is what the listbox pattern is built on, so the
 * paint cannot drift from what a screen reader is told.
 */
const KBD =
  "inline-flex h-[18px] min-w-[18px] items-center justify-center rounded-[5px] border border-border-subtle bg-secondary px-1.5 font-mono text-[10px] leading-none text-faint";
const GROUP_LABEL = "px-2 pt-2 pb-1 text-[10px] font-semibold tracking-[0.1em] text-faint uppercase";
const COMMAND_ITEM =
  "flex w-full min-h-[34px] cursor-pointer items-center gap-3 rounded-md border border-transparent bg-transparent px-2 text-left font-sans text-base text-muted-foreground outline-none hover:bg-accent aria-selected:border-brand-border aria-selected:bg-brand-soft aria-selected:text-foreground focus-visible:ring-2 focus-visible:ring-ring";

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
 * Console 2.0 adds the second half of a command palette: the objects. A reader
 * who knows a trace id, a session id, a channel or a model should not have to
 * find the list page it lives on first. The object reads are debounced and only
 * fire once the query is long enough to be selective, so opening the palette
 * costs nothing.
 *
 * The component is mounted once, above the routes. Escape, focus trapping, the
 * portal and focus return are Radix Dialog's; the arrow-key model is ours
 * because focus stays in the input, which is what makes typing and moving at
 * the same time work.
 */
function useDebounced(value, delay) {
  const [debounced, setDebounced] = useState(value);
  useEffect(() => {
    const timer = setTimeout(() => setDebounced(value), delay);
    return () => clearTimeout(timer);
  }, [value, delay]);
  return debounced;
}

export function CommandPalette({ open, onOpenChange, user }) {
  const { t, language, setLanguage } = useI18n();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const [query, setQuery] = useState("");
  const [active, setActive] = useState(0);
  const listRef = useRef(null);
  const needle = useDebounced(query.trim(), 220);
  const objectQuery = needle.length >= 4 ? needle : "";

  // The object reads. They are parked below four characters, and the cache
  // makes the second open of the same query free.
  const traces = useJSON(
    objectQuery ? apiURL(apiPaths.traces, { q: objectQuery, page_size: "5", window: "all" }) : null,
    [objectQuery],
  );
  const sessions = useJSON(
    objectQuery ? apiURL(apiPaths.sessions, { q: objectQuery, page_size: "4", window: "all" }) : null,
    [objectQuery],
  );
  const channels = useJSON(apiPaths.providers, []);
  const models = useJSON(apiPaths.models, []);

  // The object rows. They are only present while a selective query is typed,
  // and they are built here rather than inside `items` so the memo below stays
  // about the static destinations and actions.
  const objectItems = useMemo(() => {
    if (!objectQuery) {
      return [];
    }
    const group = t("palette.objects");
    const needleLower = objectQuery.toLowerCase();
    const rows = [];
    for (const item of (traces.data?.items || []).slice(0, 5)) {
      const id = String(item.trace_id || item.id || "");
      if (!id) continue;
      rows.push({
        id: `trace-${id}`,
        kind: "object",
        group,
        label: id,
        detail: `${item.model || ""} · ${item.status_code ?? ""}`,
        icon: "activity",
        to: buildTraceLink(id, "palette"),
      });
    }
    for (const item of (sessions.data?.items || []).slice(0, 4)) {
      const id = String(item.session_id || item.id || "");
      if (!id) continue;
      rows.push({
        id: `session-${id}`,
        kind: "object",
        group,
        label: id,
        detail: t("traffic.tabSessions"),
        icon: "layers",
        to: `/sessions/${encodeURIComponent(id)}`,
      });
    }
    for (const item of (channels.data?.items || []).slice(0, 4)) {
      const label = String(item.name || item.id || "");
      if (!label.toLowerCase().includes(needleLower)) continue;
      rows.push({
        id: `channel-${item.id}`,
        kind: "object",
        group,
        label,
        detail: t("nav.providers"),
        icon: "plug",
        to: `/channels/${encodeURIComponent(item.id)}`,
      });
    }
    for (const item of (models.data?.items || []).slice(0, 4)) {
      const label = String(item.model || item.id || "");
      if (!label.toLowerCase().includes(needleLower)) continue;
      rows.push({
        id: `model-${label}`,
        kind: "object",
        group,
        label,
        detail: t("nav.models"),
        icon: "box",
        to: `/models/${encodeURIComponent(label)}`,
      });
    }
    return rows;
  }, [channels.data, models.data, objectQuery, sessions.data, t, traces.data]);

  const items = useMemo(() => {
    const destinations = navGroups(user).flatMap((group) =>
      group.items.map((item) => ({
        id: item.to,
        kind: "destination",
        group: t(group.labelKey),
        label: t(item.labelKey),
        detail: item.to,
        icon: item.icon,
        to: item.to,
      })),
    );
    return [
      ...destinations,
      ...objectItems,
      {
        id: "action-refresh",
        kind: "action",
        group: t("palette.actions"),
        label: t("palette.refresh"),
        detail: "",
        icon: "refresh",
        run: () => queryClient.invalidateQueries(),
      },
      {
        id: "action-theme",
        kind: "action",
        group: t("palette.actions"),
        label: t("palette.toggleTheme"),
        detail: "",
        icon: "theme",
        run: () => {
          const next = currentTheme() === "dark" ? "light" : "dark";
          window.localStorage.setItem(THEME_KEY, next);
          applyTheme(next);
        },
      },
      {
        id: "action-language",
        kind: "action",
        group: t("palette.actions"),
        label: t("palette.toggleLanguage"),
        detail: "",
        icon: "language",
        run: () => setLanguage(language === "zh-CN" ? "en" : "zh-CN"),
      },
    ];
  }, [language, objectItems, queryClient, setLanguage, t, user]);

  const filtered = useMemo(() => {
    const needle = query.trim().toLowerCase();
    if (!needle) {
      return items;
    }
    return items.filter((item) =>
      `${item.label} ${item.group} ${item.detail}`.toLowerCase().includes(needle),
    );
  }, [items, query]);

  // A query change is a new list; the old row index would highlight whatever
  // happened to land in that slot.
  useEffect(() => {
    setActive(0);
  }, [query]);

  useEffect(() => {
    if (!open) {
      return;
    }
    setQuery("");
    setActive(0);
  }, [open]);

  // Keep the highlighted row visible when the list is longer than its box.
  useEffect(() => {
    const list = listRef.current;
    if (!list) {
      return;
    }
    const selected = list.querySelector('[data-selected="true"]');
    selected?.scrollIntoView({ block: "nearest" });
  }, [active, filtered.length]);

  // A language switch rebuilds the list and can shrink it under the old
  // index; render and Enter both read this clamped value.
  const activeIndex = filtered.length ? Math.min(active, filtered.length - 1) : 0;
  const close = () => onOpenChange(false);

  const choose = (item) => {
    if (!item) {
      return;
    }
    close();
    if (item.kind === "destination" || item.kind === "object") {
      navigate(item.to);
      return;
    }
    item.run();
  };

  const move = (delta) => {
    if (!filtered.length) {
      return;
    }
    setActive((current) => (Math.min(current, filtered.length - 1) + delta + filtered.length) % filtered.length);
  };

  const onKeyDown = (event) => {
    if (event.key === "ArrowDown") {
      event.preventDefault();
      move(1);
      return;
    }
    if (event.key === "ArrowUp") {
      event.preventDefault();
      move(-1);
      return;
    }
    if (event.key === "Home") {
      event.preventDefault();
      setActive(0);
      return;
    }
    if (event.key === "End") {
      event.preventDefault();
      setActive(Math.max(0, filtered.length - 1));
      return;
    }
    if (event.key === "Enter") {
      event.preventDefault();
      choose(filtered[activeIndex]);
    }
  };

  // One group heading when the group changes. Filtering keeps the source order,
  // so the headings stay in the same place as the rail's groups do.
  let previousGroup = null;

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent
        className="overflow-hidden"
        aria-label={t("palette.title")}
        style={{ top: "12vh", translate: "-50% 0", width: "min(640px, calc(100vw - 32px))", maxWidth: "none", padding: 0 }}
      >
        <DialogTitle className="sr-only">{t("palette.title")}</DialogTitle>
        <DialogDescription className="sr-only">{t("palette.placeholder")}</DialogDescription>
        <div className="flex items-center gap-3 border-b border-border-subtle p-4">
          <span className="grid place-items-center text-faint" aria-hidden="true">
            <Search size={16} />
          </span>
          <input
            className="min-w-0 flex-1 border-0 bg-transparent font-sans text-md leading-snug text-foreground outline-none placeholder:text-faint"
            autoFocus
            type="text"
            role="combobox"
            aria-expanded="true"
            aria-autocomplete="list"
            value={query}
            onChange={(event) => setQuery(event.target.value)}
            onKeyDown={onKeyDown}
            placeholder={t("palette.placeholder")}
            aria-label={t("palette.placeholder")}
            aria-controls="command-list"
            aria-activedescendant={filtered[activeIndex] ? `command-${filtered[activeIndex].id}` : undefined}
            autoComplete="off"
            spellCheck="false"
          />
          <kbd className={KBD}>esc</kbd>
        </div>

        <div
          className="max-h-[min(420px,56vh)] overflow-y-auto p-2"
          id="command-list"
          role="listbox"
          aria-label={t("palette.title")}
          ref={listRef}
        >
          {filtered.length ? (
            filtered.map((item, index) => {
              const heading = item.group !== previousGroup ? item.group : null;
              previousGroup = item.group;
              return (
                <React.Fragment key={item.id}>
                  {heading ? <div className={GROUP_LABEL}>{heading}</div> : null}
                  <button
                    id={`command-${item.id}`}
                    type="button"
                    role="option"
                    aria-selected={index === activeIndex}
                    data-selected={index === activeIndex ? "true" : "false"}
                    className={COMMAND_ITEM}
                    tabIndex={-1}
                    onMouseEnter={() => setActive(index)}
                    onClick={() => choose(item)}
                  >
                    <span className="grid flex-none place-items-center" aria-hidden="true">
                      <NavIcon name={item.icon} size={16} className={index === activeIndex ? "text-brand" : "text-faint"} />
                    </span>
                    <span className="min-w-0 flex-1 truncate">{item.label}</span>
                    {item.detail ? <span className="flex-none font-mono text-[10px] text-faint max-[720px]:hidden">{item.detail}</span> : null}
                  </button>
                </React.Fragment>
              );
            })
          ) : (
            <p className="m-0 px-4 py-8 text-center text-sm text-faint">{t("palette.empty")}</p>
          )}
        </div>

        <div className="flex items-center gap-2 border-t border-border-subtle px-4 py-2 text-xs text-faint" aria-hidden="true">
          <kbd className={KBD}>↑</kbd>
          <kbd className={KBD}>↓</kbd>
          <span className="ml-1">{t("palette.move")}</span>
          <kbd className={cn(KBD, "ml-2")}>↵</kbd>
          <span className="ml-1">{t("palette.openHint")}</span>
        </div>
      </DialogContent>
    </Dialog>
  );
}
