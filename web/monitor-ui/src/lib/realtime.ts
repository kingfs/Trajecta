import type { JSONPayload } from "./api";
// The explicit extension is what lets the unit tests import this module in
// node, which does not resolve extensionless specifiers.
import { apiPaths } from "./api.ts";

/*
 * The realtime socket, from the browser's side.
 *
 * Every page used to poll: `refetchInterval: 60_000` on eight reads, plus a
 * `setInterval` in the sidebar, plus a second polling loop inside the SSE
 * reconnect. The console now opens one WebSocket, tells the server which topics
 * it is showing, and refetches a read when the server says that read's topic
 * changed.
 *
 * What a topic is, and which reads belong to it, is the one piece of knowledge
 * both halves have to agree on. It is written down here as URL prefixes rather
 * than as a list of call sites, because the call site is TanStack Query: every
 * Monitor read goes through `useJSON`, the query key carries the request URL,
 * and the URL already says what the read is about. `useJSON` therefore registers
 * itself, and a page gets push-freshness without knowing the socket exists.
 */

/**
 * Topic -> the request paths it covers. A read matches the longest prefix it
 * starts with, so a narrower topic added later wins over a broader one.
 */
export const REALTIME_TOPIC_PREFIXES = {
  // Every read a recorded request moves: the lists, the aggregates, the
  // findings, the analysis queue, and the routing and upstream views that are
  // derived from the same records.
  traffic: [
    "/api/traces",
    "/api/sessions",
    "/api/overview",
    // API usage quality reads aggregate the same request index as the
    // overview; a new recorded request invalidates them with the traffic topic.
    "/api/usage",
    // The onboarding checklist reads the same three facts traffic and channel
    // writes change (channel configuration, tokens are refreshed by the write
    // that made them, and a newly indexed trace completes the trace step).
    "/api/onboarding",
    "/api/findings",
    // The masked-credential pairs are written in the same finalize step that
    // indexes the trace, so a screen showing them is exactly as stale as the
    // traffic lists and belongs on the same topic.
    "/api/secret-masks",
    "/api/analysis",
    "/api/settings/analysis-queue",
    "/api/routing",
    "/api/upstreams",
    "/api/models",
    "/api/channels",
  ],
  // The runtime event feed, which is what the sidebar badge and the events page
  // read.
  events: ["/api/events"],
  // Host, process and database samples. The server samples these on one timer
  // shared by every open tab, and only while a tab is showing them.
  system: ["/api/system"],
};

/**
 * Collection roots whose direct children are single-record reads.
 *
 * A trace detail page reads `/api/traces/<id>` and its sub-resources. Those are
 * a snapshot of one completed exchange: the cassette is the source of truth for
 * replay and detail views and does not change while the reader is on the page.
 * Subscribing them to `traffic` is what made a viewer refetch six endpoint reads
 * - one of them a live reparse of the cassette - on every request the proxy
 * recorded, so the page looked like it was loading forever. The same applies to
 * the other detail pages, whose records are also only refreshed by an action
 * they perform themselves.
 *
 * The collection root (`/api/traces`, `/api/sessions`, ...) stays live; only a
 * URL below it is a snapshot. Keep this next to the topic table because it is
 * the other half of the same URL rule.
 */
const REALTIME_SNAPSHOT_ROOTS = ["/api/traces", "/api/sessions", "/api/models", "/api/channels", "/api/upstreams"];

/**
 * Collection sub-resources that are live aggregates rather than one record.
 * They live below a snapshot root, so the snapshot rule would otherwise
 * classify the traffic filter options as immutable and never refresh them when
 * a new request is recorded.
 */
const REALTIME_LIVE_SUBPATHS = ["/api/traces/filter-options"];

function isSnapshotURL(url: JSONPayload) {
  const path = url.split("?")[0].replace(/\/+$/, "");
  if (REALTIME_LIVE_SUBPATHS.includes(path)) {
    return false;
  }
  return REALTIME_SNAPSHOT_ROOTS.some((root) => path.startsWith(`${root}/`));
}

/** The topic a request URL belongs to, or "" for a read nothing pushes for. */
export function realtimeTopicForURL(url: JSONPayload) {
  if (typeof url !== "string" || !url.startsWith("/")) {
    return "";
  }
  if (isSnapshotURL(url)) {
    return "";
  }
  let match = "";
  let matchLength = -1;
  for (const [topic, prefixes] of Object.entries(REALTIME_TOPIC_PREFIXES)) {
    for (const prefix of prefixes) {
      if (url.startsWith(prefix) && prefix.length > matchLength) {
        match = topic;
        matchLength = prefix.length;
      }
    }
  }
  return match;
}

/*
 * A record-scoped change: the server names the kind and the id so a detail read
 * can be invalidated without refetching the whole collection. `matchingResourceKeys`
 * is pure so the rule is testable without a socket.
 *
 * The Go realtime hub currently sends only `{topic}` changes, so this path is
 * dormant on the wire today; it stays as a compatible receiver for a producer
 * that adds `kind` and `id`.
 */
const RESOURCE_PATHS: Record<string, string> = {
  trace: "traces",
  session: "sessions",
  model: "models",
  channel: "channels",
};

export type RealtimeChange = { topic?: string; kind?: string; id?: string };

/** URL prefix of a single record, or "" when the change is not record-scoped. */
export function resourceURLPrefix(kind?: string, id?: string): string {
  if (!kind || !id) {
    return "";
  }
  const path = RESOURCE_PATHS[kind];
  if (!path) {
    return "";
  }
  return `/api/${path}/${encodeURIComponent(id)}`;
}

/** The registered keys a record-scoped change must invalidate. */
export function matchingResourceKeys(keys: readonly (readonly unknown[])[], kind?: string, id?: string): (readonly unknown[])[] {
  const prefix = resourceURLPrefix(kind, id);
  if (!prefix) {
    return [];
  }
  return keys.filter(
    (key) => key[0] === "GET" && typeof key[1] === "string" && (String(key[1]).split("?")[0] ?? "").replace(/\/+$/, "") === prefix,
  );
}

/** The socket URL. The HttpOnly session cookie authenticates the upgrade. */
export function realtimeSocketURL(location = window.location) {
  const url = new URL(apiPaths.eventsSocket, location.href);
  url.protocol = url.protocol === "https:" ? "wss:" : "ws:";
  return url.toString();
}

/*
 * The registry of mounted reads, by topic.
 *
 * It lives outside React on purpose. The provider is the only component that
 * opens a socket, and it needs the union of the topics the mounted pages care
 * about; a context would mean every `useJSON` call site sits under a provider
 * and re-renders when any other page subscribes. A module-level map plus a
 * change listener keeps the socket out of the render path: registering and
 * unregistering are not state changes, they are presence.
 */
const registrations = new Map<string, JSONPayload>();
const registryListeners = new Set<() => void>();
let nextRegistrationId = 1;

function notifyRegistryChanged() {
  for (const listener of registryListeners) {
    listener();
  }
}

/**
 * Register one mounted query under its topic. Returns the function that
 * unregisters it, which is what a `useEffect` cleanup returns.
 */
export function registerRealtimeQuery(topic: JSONPayload, queryKey: JSONPayload) {
  if (!topic || !queryKey) {
    return () => {};
  }
  let entries = registrations.get(topic);
  if (!entries) {
    entries = new Map<JSONPayload, JSONPayload>();
    registrations.set(topic, entries);
  }
  const id = nextRegistrationId++;
  entries.set(id, queryKey);
  notifyRegistryChanged();
  return () => {
    const current = registrations.get(topic);
    if (!current?.has(id)) {
      return;
    }
    current.delete(id);
    if (current.size === 0) {
      registrations.delete(topic);
    }
    notifyRegistryChanged();
  };
}

/** Every topic with at least one mounted read, which is what the server is sent. */
export function registeredRealtimeTopics() {
  return [...registrations.keys()].sort();
}

/** The query keys currently registered for one topic. */
export function registeredRealtimeQueries(topic: JSONPayload) {
  return [...(registrations.get(topic)?.values() ?? [])];
}

/** Listen for subscribe-set changes; returns the unsubscribe function. */
export function subscribeRealtimeRegistry(listener: JSONPayload) {
  registryListeners.add(listener);
  return () => {
    registryListeners.delete(listener);
  };
}

/*
 * Connection state, for the indicator in the sidebar.
 *
 * The console has no refresh timers left, so "is anything pushing to me?" is a
 * question a reader can reasonably ask and cannot answer by watching a spinner.
 * The state is a module value with a listener set for the same reason the
 * registry is: the provider owns the socket and does not re-render on it, and
 * the one component that shows the state should not pull the whole app into a
 * render per reconnect.
 *
 * Three states, because the reader's next question differs: "connecting" means
 * wait, "retrying" means the server is not there and the console is backing off
 * to a five-minute cap, and "connected" means what is on screen is being kept
 * current. The indicator draws a different glyph for each and says which one it
 * is in its tooltip.
 */
export const RealtimeStatus = {
  /** An attempt is in flight: the first one, or the one a backoff scheduled. */
  CONNECTING: "connecting",
  /** The socket is open and the tab is subscribed. */
  CONNECTED: "connected",
  /** The socket closed and the next attempt is waiting out its backoff. */
  RETRYING: "retrying",
};

let realtimeStatus = RealtimeStatus.CONNECTING;
const statusListeners = new Set<() => void>();

export function currentRealtimeStatus() {
  return realtimeStatus;
}

export function setRealtimeStatus(next: JSONPayload) {
  if (realtimeStatus === next) {
    return;
  }
  realtimeStatus = next;
  for (const listener of statusListeners) {
    listener();
  }
}

export function subscribeRealtimeStatus(listener: JSONPayload) {
  statusListeners.add(listener);
  return () => {
    statusListeners.delete(listener);
  };
}
