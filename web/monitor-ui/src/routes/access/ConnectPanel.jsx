import React, { useCallback, useEffect, useMemo, useState } from "react";
import { Link, useSearchParams } from "react-router-dom";
import { CheckCircle2, Circle, CircleAlert, LoaderCircle, RotateCw, XCircle } from "lucide-react";
import { toast } from "sonner";
import { Badge } from "../../components/ui/badge";
import { Button } from "../../components/ui/button";
import { Input, Label } from "../../components/ui/input";
import { Panel } from "../../components/ui/surface";
import { CodeBlock } from "../../components/common/Display";
import { useI18n } from "../../lib/i18n";
import { copyText } from "../../lib/clipboard";
import { apiPaths, requestJSON } from "../../lib/api";
import { useJSON } from "../../hooks/useJSON";
import {
  HARNESS_RECIPES,
  VERIFICATION_CHECK_IDS,
  VERIFICATION_ENDPOINTS,
  authVerificationOutcome,
  channelVerificationOutcome,
  harnessRecipe,
  harnessWhere,
  isCrossOrigin,
  normalizeBaseURL,
  proxyProbeOutcome,
  recipeBaseURL,
  recipeEnvBlock,
  recipeRequest,
  verificationSummary,
} from "./connectWizard";

const PAGE_ORIGIN = typeof window === "undefined" ? "http://localhost:8080" : window.location.origin;
const PROBE_TIMEOUT_MS = 6000;

const initialChecks = () =>
  Object.fromEntries(VERIFICATION_CHECK_IDS.map((id) => [id, { status: "idle" }]));

/*
 * 接入 → 客户端: a harness-first wizard.
 *
 * The old panel rendered three curl recipes at once, which assumed the reader
 * already knew which protocol their client speaks and left them scrolling past
 * two they did not need. The wizard asks the harness first, derives the exact
 * base URL that harness needs, and then verifies the deployment end to end.
 *
 * The verification is the point of this page and it is not decorative: it calls
 * the proxy's model-list endpoint, the Monitor's auth status and token list, and
 * the model square, and it reports pass or fail with the reason. A green check
 * that only measured "the page is still open" was the thing worth replacing.
 */
export function ConnectPanel() {
  const { t } = useI18n();
  const [searchParams, setSearchParams] = useSearchParams();
  const harnessID = harnessWhere(searchParams.get("harness"));
  const recipe = harnessRecipe(harnessID);
  // The proxy listens on its own port, and in a container deployment that port
  // is remapped again by the host, so the server cannot know the address a
  // browser should use. `/api/about` reports the listener it was configured
  // with; that is shown as a hint, while the field itself keeps the page's own
  // origin as its default - the same host, which is the only thing the browser
  // can observe - and stays editable.
  const about = useJSON(apiPaths.about, []);
  const reportedOrigin = (about.data?.proxy_base_url || "").trim();
  const [proxyOrigin, setProxyOrigin] = useState(PAGE_ORIGIN);
  const [checks, setChecks] = useState(initialChecks);
  const listenerHint = reportedOrigin && reportedOrigin !== PAGE_ORIGIN ? reportedOrigin : "";

  const baseOrigin = normalizeBaseURL(proxyOrigin, PAGE_ORIGIN);
  const baseURL = recipeBaseURL(recipe, baseOrigin);
  const envBlock = useMemo(() => recipeEnvBlock(recipe, baseOrigin), [recipe, baseOrigin]);
  const requestSnippet = useMemo(() => recipeRequest(recipe), [recipe]);

  const selectHarness = (id) => {
    const next = new URLSearchParams(searchParams);
    if (id === HARNESS_RECIPES[0].id) {
      next.delete("harness");
    } else {
      next.set("harness", id);
    }
    setSearchParams(next);
  };

  const settle = useCallback((id, outcome) => {
    setChecks((current) => ({
      ...current,
      [id]: {
        status: outcome.ok ? "pass" : "fail",
        unknown: Boolean(outcome.unknown),
        reasonKey: outcome.reasonKey,
        params: outcome.params || {},
        detail: outcome.detail || "",
      },
    }));
  }, []);

  const start = useCallback((id) => {
    setChecks((current) => ({ ...current, [id]: { status: "running" } }));
  }, []);

  /*
   * Proxy reachability. A same-origin answer is inspectable - JSON means the
   * proxy answered, HTML means the Monitor's SPA fallback did - while a
   * cross-origin request is opaque under CORS and can only honestly report that
   * the browser completed it. A rejected fetch is the real failure: unreachable,
   * refused, or blocked as mixed content.
   */
  const checkProxy = useCallback(async () => {
    const url = `${baseOrigin}${VERIFICATION_ENDPOINTS.proxy}`;
    const crossOrigin = isCrossOrigin(url, PAGE_ORIGIN);
    start("proxy");
    const controller = new AbortController();
    const timer = window.setTimeout(() => controller.abort(), PROBE_TIMEOUT_MS);
    try {
      const response = await fetch(url, {
        method: "GET",
        cache: "no-store",
        mode: crossOrigin ? "no-cors" : "cors",
        headers: { Accept: "application/json" },
        signal: controller.signal,
      });
      settle(
        "proxy",
        proxyProbeOutcome({
          crossOrigin,
          status: response.status,
          contentType: response.headers?.get?.("content-type") || "",
        }),
      );
    } catch (error) {
      // The origin decides how a rejection is read: same-origin, it is the
      // proxy; cross-origin, it is the browser's own CSP refusing to ask.
      settle("proxy", proxyProbeOutcome({ crossOrigin, errorMessage: error?.message || String(error) }));
    } finally {
      window.clearTimeout(timer);
    }
  }, [baseOrigin, settle, start]);

  // Auth state: whether the deployment requires a token, and whether the
  // signed-in reader holds an active one. The token list is read only when a
  // token is actually required.
  const checkAuth = useCallback(async () => {
    start("auth");
    try {
      const statusPayload = await requestJSON(VERIFICATION_ENDPOINTS.authStatus);
      if (statusPayload?.auth_required === false) {
        settle("auth", authVerificationOutcome({ statusPayload }));
        return;
      }
      let tokensPayload = null;
      let sessionError = "";
      try {
        tokensPayload = await requestJSON(VERIFICATION_ENDPOINTS.authTokens);
      } catch (error) {
        sessionError = error?.message || String(error);
      }
      settle("auth", authVerificationOutcome({ statusPayload, tokensPayload, sessionError }));
    } catch (error) {
      settle("auth", authVerificationOutcome({ errorMessage: error?.message || String(error) }));
    }
  }, [settle, start]);

  // At least one enabled channel has to be able to serve a model, or the
  // client's first request cannot succeed however correct its base URL is.
  const checkChannels = useCallback(async () => {
    start("channels");
    try {
      const modelSquare = await requestJSON(VERIFICATION_ENDPOINTS.modelSquare);
      let channelSettings = null;
      if (!((Number(modelSquare?.summary?.channels) || 0) > 0)) {
        try {
          channelSettings = await requestJSON(VERIFICATION_ENDPOINTS.channelSettings);
        } catch {
          channelSettings = null;
        }
      }
      settle("channels", channelVerificationOutcome({ modelSquare, channelSettings }));
    } catch (error) {
      settle("channels", channelVerificationOutcome({ errorMessage: error?.message || String(error) }));
    }
  }, [settle, start]);

  useEffect(() => {
    checkAuth();
    checkChannels();
  }, [checkAuth, checkChannels]);

  // The proxy address is the one input that changes the check, so it is
  // re-probed as the reader types (debounced) rather than only on demand.
  useEffect(() => {
    const timer = window.setTimeout(() => {
      checkProxy();
    }, 350);
    return () => window.clearTimeout(timer);
  }, [checkProxy]);

  const summary = verificationSummary(checks);
  const copy = async (value) => {
    if (await copyText(value)) {
      toast.success(t("common.copied"));
    } else {
      toast.error(t("common.copyFailed"));
    }
  };

  return (
    <>
      <Panel header={t("connect.step.harness")}>
        <div className="flex flex-wrap gap-2" role="group" aria-label={t("connect.step.harness")}>
          {HARNESS_RECIPES.map((option) => {
            const active = option.id === harnessID;
            return (
              <Button
                key={option.id}
                variant={active ? "primary" : "ghost"}
                type="button"
                aria-pressed={active}
                onClick={() => selectHarness(option.id)}
              >
                {t(option.labelKey)}
              </Button>
            );
          })}
        </div>
        <p className="m-0 mt-2 text-xs leading-relaxed text-muted-foreground">{t("connect.step.harnessHint")}</p>
        <p className="m-0 mt-2 text-xs leading-relaxed text-muted-foreground">{t(recipe.hintKey)}</p>
      </Panel>

      <Panel header={t("connect.step.recipe")}>
        <div className="flex flex-col gap-4">
          <div className="flex flex-col gap-1.5">
            <Label htmlFor="connect-proxy-origin">{t("connect.proxyAddress")}</Label>
            <div className="flex flex-wrap items-center gap-2">
              <Input
                id="connect-proxy-origin"
                className="min-w-60 flex-1 sm:max-w-96"
                value={proxyOrigin}
                onChange={(event) => setProxyOrigin(event.target.value)}
                placeholder={PAGE_ORIGIN}
                spellCheck={false}
                autoComplete="off"
              />
              <Button variant="ghost" type="button" onClick={() => setProxyOrigin(PAGE_ORIGIN)}>
                {t("connect.usePageOrigin")}
              </Button>
            </div>
            <p className="m-0 text-xs leading-relaxed text-muted-foreground">{t("connect.proxyAddressHint")}</p>
            {listenerHint ? (
              <p className="m-0 text-xs leading-relaxed text-faint">{t("connect.listenerHint", { origin: listenerHint })}</p>
            ) : null}
          </div>

          <RecipeBlock
            label={t("connect.baseURL")}
            value={baseURL}
            copyLabel={t("common.copy")}
            onCopy={() => copy(baseURL)}
            mono
          />
          <RecipeBlock
            label={t("connect.envSnippet")}
            value={envBlock}
            copyLabel={t("common.copy")}
            onCopy={() => copy(envBlock)}
          />
          <RecipeBlock
            label={t("connect.requestSnippet")}
            value={requestSnippet}
            copyLabel={t("common.copy")}
            onCopy={() => copy(requestSnippet)}
          />
          <p className="m-0 text-xs leading-relaxed text-muted-foreground">
            {t("connect.copyHint")}{" "}
            <Link to="/connect?tab=tokens" className="text-brand underline-offset-4 hover:underline">
              {t("connect.goTokens")}
            </Link>
          </p>
        </div>
      </Panel>

      <Panel
        header={t("connect.step.verify")}
        actions={
          <Button
            variant="ghost"
            size="sm"
            type="button"
            onClick={() => {
              checkProxy();
              checkAuth();
              checkChannels();
            }}
          >
            <RotateCw size={13} aria-hidden="true" />
            {t("connect.verify.retryAll")}
          </Button>
        }
      >
        <div className="flex flex-col gap-3">
          <p className="m-0 text-xs leading-relaxed text-muted-foreground">{t("connect.step.verifyHint")}</p>
          <ul className="m-0 flex list-none flex-col gap-2 p-0">
            <CheckRow
              label={t("connect.verify.checkProxy")}
              check={checks.proxy}
              t={t}
              onRetry={checkProxy}
              target={baseURL}
              hintCommand={`curl -i -sS ${baseOrigin}/v1/models`}
            />
            <CheckRow
              label={t("connect.verify.checkAuth")}
              check={checks.auth}
              t={t}
              onRetry={checkAuth}
              target="/api/auth/status"
            />
            <CheckRow
              label={t("connect.verify.checkChannels")}
              check={checks.channels}
              t={t}
              onRetry={checkChannels}
              target="/api/model-square"
            />
          </ul>
          <div className="flex flex-wrap items-center gap-2" aria-live="polite">
            {summary.settled ? (
              summary.allPassed ? (
                <Badge tone="success" dot>{t("connect.verify.allPassed")}</Badge>
              ) : summary.failed ? (
                <Badge tone="danger" dot>{t("connect.verify.failedCount", { count: summary.failed })}</Badge>
              ) : (
                <Badge tone="warning" dot>{t("connect.verify.blockedCount", { count: summary.unknown })}</Badge>
              )
            ) : (
              <Badge dot>{t("connect.verify.running")}</Badge>
            )}
            {checks.auth?.status === "fail" ? (
              <Button asChild variant="link" size="sm">
                <Link to="/connect?tab=tokens">{t("connect.verify.goTokens")}</Link>
              </Button>
            ) : null}
            {checks.channels?.status === "fail" ? (
              <Button asChild variant="link" size="sm">
                <Link to="/channels">{t("connect.verify.goChannels")}</Link>
              </Button>
            ) : null}
          </div>
        </div>
      </Panel>
    </>
  );
}

function RecipeBlock({ label, value, copyLabel, onCopy, mono = false }) {
  return (
    <div className="flex min-w-0 flex-col gap-1.5">
      <div className="flex items-center justify-between gap-2">
        <span className="text-xs font-medium text-muted-foreground">{label}</span>
        <Button variant="ghost" size="sm" type="button" onClick={onCopy} aria-label={`${copyLabel} ${label}`}>
          {copyLabel}
        </Button>
      </div>
      {mono ? (
        <code className="min-w-0 overflow-x-auto rounded-md border border-border-subtle bg-[var(--surface-inset)] px-3 py-2 font-mono text-sm break-all text-foreground">
          {value}
        </code>
      ) : (
        <CodeBlock value={value} />
      )}
    </div>
  );
}

function CheckRow({ label, check, t, onRetry, target, hintCommand = "" }) {
  const status = check?.status || "idle";
  const icon =
    status === "pass" ? (
      <CheckCircle2 size={16} aria-hidden="true" className="text-success" />
    ) : status === "fail" ? (
      check?.unknown ? (
        <CircleAlert size={16} aria-hidden="true" className="text-warning" />
      ) : (
        <XCircle size={16} aria-hidden="true" className="text-danger" />
      )
    ) : status === "running" ? (
      <LoaderCircle size={16} aria-hidden="true" className="animate-spin text-muted-foreground" />
    ) : (
      <Circle size={16} aria-hidden="true" className="text-faint" />
    );
  const reason =
    status === "pass" || status === "fail"
      ? t(check.reasonKey, check.params || {})
      : status === "running"
        ? t("connect.verify.running")
        : t("connect.verify.idle");
  return (
    <li className="grid grid-cols-[1rem_minmax(0,1fr)_auto] items-start gap-3 rounded-md border border-border-subtle px-3 py-2">
      <span className="mt-0.5">{icon}</span>
      <span className="flex min-w-0 flex-col gap-0.5">
        <span className="text-sm font-medium text-foreground">{label}</span>
        {check?.unknown && hintCommand ? (
          <span className="mono text-xs text-faint break-all">{hintCommand}</span>
        ) : null}
        <span
          className={
            status === "fail"
              ? check?.unknown
                ? "text-xs text-warning"
                : "text-xs text-danger"
              : "text-xs text-muted-foreground"
          }
        >
          {reason}
          {check?.detail ? <span className="ml-1.5 font-mono text-faint">{check.detail}</span> : null}
        </span>
        <span className="font-mono text-xs text-faint">{target}</span>
      </span>
      <Button
        variant="ghost"
        size="icon-sm"
        type="button"
        onClick={onRetry}
        disabled={status === "running"}
        aria-label={`${t("connect.verify.retry")}: ${label}`}
      >
        {status === "running" ? (
          <LoaderCircle size={13} aria-hidden="true" className="animate-spin" />
        ) : (
          <RotateCw size={13} aria-hidden="true" />
        )}
      </Button>
    </li>
  );
}
