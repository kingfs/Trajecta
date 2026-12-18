import { useCallback, useEffect, useMemo, useState } from "react";
import type { JSONPayload } from "../lib/api";
import { apiPaths, requestJSON } from "../lib/api.ts";
import { mergeViews } from "../lib/sessionSteps.ts";
import { useJSON } from "./useJSON.ts";

/*
 * One window of a session's step model, shared by the trace page's 轨迹 and 统计
 * tabs and by the session page.
 *
 * The first request is the numeric half (`section=numbers`): it reads only the
 * logs index, so the page can paint the window summary without touching a
 * cassette. The recorded content (`section=content`) is a separate request that
 * the panel triggers explicitly; once it has loaded, older/newer pages use the
 * same content section. Both reads go through `useJSON`, which gives them the
 * query cache and the realtime invalidation every other read has.
 *
 * Older and newer pages are fetched on demand and merged around the first
 * content page, so a session longer than one window can be walked in both
 * directions without a rebuild of the whole session: the server keeps
 * returning one page at a time and the merge renumbers the turns so the list
 * stays contiguous.
 *
 * Paging is by trace id, never by offset: a trace recorded while the page is
 * open must not shift the window (that is the classic reason a "load more"
 * button repeats or skips a row).
 */

export const STEP_PAGE_SIZE = 100;

export function useSessionSteps({ traceID, sessionID }: JSONPayload) {
  const identity = traceID ? `trace:${traceID}` : sessionID ? `session:${sessionID}` : "";
  const numbersURL = useMemo(() => {
    if (traceID) return apiPaths.traceSessionSteps(traceID, { limit: STEP_PAGE_SIZE, section: "numbers" });
    if (sessionID) return apiPaths.sessionSteps(sessionID, { limit: STEP_PAGE_SIZE, section: "numbers" });
    return null;
  }, [traceID, sessionID]);
  const contentURL = useMemo(() => {
    if (traceID) return apiPaths.traceSessionSteps(traceID, { limit: STEP_PAGE_SIZE, section: "content" });
    if (sessionID) return apiPaths.sessionSteps(sessionID, { limit: STEP_PAGE_SIZE, section: "content" });
    return null;
  }, [traceID, sessionID]);
  // The numbers half is the page's first read. It deliberately does not keep
  // the previous window's payload: a different trace must not show stale
  // numbers while its own index read is in flight.
  const {
    data: numbersPage,
    loading: numbersLoading,
    error: numbersError,
  } = useJSON(numbersURL, [traceID, sessionID], {
    placeholderData: undefined,
  });
  // Content is tied to the window identity the reader asked for. A new trace
  // or session therefore starts on numbers again even though this hook stays
  // mounted across the navigation.
  const [contentFor, setContentFor] = useState("");
  const [contentAttempt, setContentAttempt] = useState(0);
  const contentRequested = Boolean(identity) && contentFor === identity;
  const {
    data: contentPage,
    loading: contentLoading,
    error: contentError,
  } = useJSON(contentRequested ? contentURL : null, [traceID, sessionID, contentAttempt], {
    placeholderData: undefined,
  });
  const requestContent = useCallback(() => {
    if (identity) setContentFor(identity);
  }, [identity]);
  const retryContent = useCallback(() => {
    if (!identity) return;
    setContentFor(identity);
    setContentAttempt((attempt) => attempt + 1);
  }, [identity]);

  // `older` is ordered oldest first, `newer` newest last, so the concatenation
  // below reads as one session.
  const [older, setOlder] = useState<JSONPayload[]>([]);
  const [newer, setNewer] = useState<JSONPayload[]>([]);
  const [pending, setPending] = useState("");
  const [pageError, setPageError] = useState("");

  // A different trace or session is a different window; pages loaded for the
  // previous one must not be spliced into it.
  useEffect(() => {
    // The window identity is the reset trigger even though only the setters run.
    void traceID;
    void sessionID;
    setOlder([]);
    setNewer([]);
    setPageError("");
    setPending("");
  }, [traceID, sessionID]);

  const contentViews = useMemo(() => {
    if (!contentRequested || !contentPage) return [];
    return [...older, contentPage, ...newer];
  }, [contentRequested, contentPage, older, newer]);
  const contentView = useMemo(() => mergeViews(contentViews), [contentViews]);
  const view = contentView || numbersPage;

  const fetchPage = useCallback(
    async (cursor: JSONPayload) => {
      const path = traceID
        ? apiPaths.traceSessionSteps(traceID, { limit: STEP_PAGE_SIZE, section: "content", ...cursor })
        : apiPaths.sessionSteps(sessionID, { limit: STEP_PAGE_SIZE, section: "content", ...cursor });
      return requestJSON(path);
    },
    [traceID, sessionID],
  );

  const loadOlder = useCallback(async () => {
    if (pending) return;
    const before = boundaryTraceID(contentViews[0], "first");
    if (!before) return;
    setPending("older");
    setPageError("");
    try {
      const page = await fetchPage({ before });
      setOlder((current) => [page, ...current]);
    } catch (failure) {
      setPageError(failure instanceof Error ? failure.message : String(failure));
    } finally {
      setPending("");
    }
  }, [fetchPage, pending, contentViews]);

  const loadNewer = useCallback(async () => {
    if (pending) return;
    const after = boundaryTraceID(contentViews[contentViews.length - 1], "last");
    if (!after) return;
    setPending("newer");
    setPageError("");
    try {
      const page = await fetchPage({ after });
      setNewer((current) => [...current, page]);
    } catch (failure) {
      setPageError(failure instanceof Error ? failure.message : String(failure));
    } finally {
      setPending("");
    }
  }, [fetchPage, pending, contentViews]);

  return {
    view,
    loading: numbersLoading && !view,
    error: (contentView ? "" : numbersError) || pageError,
    // The content is an explicit second read; the numbers half has no pages to
    // walk and never pretends to be one.
    contentLoaded: Boolean(contentView),
    contentLoading: contentRequested && contentLoading,
    contentError: contentRequested ? contentError : "",
    loadContent: requestContent,
    retryContent,
    canLoadOlder: Boolean(contentView?.window?.has_before) && pending !== "older",
    canLoadNewer: Boolean(contentView?.window?.has_after) && pending !== "newer",
    loadingOlder: pending === "older",
    loadingNewer: pending === "newer",
    loadOlder,
    loadNewer,
  };
}

/** The first or last step's trace id, used as a paging cursor. */
function boundaryTraceID(view: JSONPayload, side: JSONPayload) {
  const turn = side === "first" ? view?.turns?.[0] : view?.turns?.[view.turns.length - 1];
  const steps = turn?.steps || [];
  return side === "first" ? steps[0]?.trace_id || "" : steps[steps.length - 1]?.trace_id || "";
}
