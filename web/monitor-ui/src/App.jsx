import React, { Suspense, useEffect, useState } from "react";
import { Surface } from "./components/ui/surface";
import { Input } from "./components/ui/input";
import { Button } from "./components/ui/button";
import { Navigate, Route, Routes, useLocation, useParams } from "react-router-dom";
import { AppShell } from "./components/AppShell";
import { RealtimeProvider } from "./components/RealtimeProvider";
import { apiPaths, clearLegacyMonitorToken, loginMonitor, logoutMonitor, requestJSON } from "./lib/api";
import { toast } from "sonner";
import { useI18n } from "./lib/i18n";
// Every page is a route-level chunk.
//
// The entry bundle used to carry all fifteen pages plus the auth shell, which is
// 1.0 MB before the browser has drawn anything. A console is opened at one URL:
// the shell, the rail and that page are the only things the first paint needs, so
// each page is loaded on demand behind one Suspense boundary. The fallback is the
// same shell the old lazy routes used, so a slow chunk is a moment of "loading"
// rather than a layout jump.
const lazyPage = (loader) => React.lazy(loader);
const AccessPage = lazyPage(() => import("./routes/AccessPage").then((m) => ({ default: m.AccessPage })));
const ProviderDetailPage = lazyPage(() => import("./routes/ChannelDetailPage").then((m) => ({ default: m.ProviderDetailPage })));
const ProvidersPage = lazyPage(() => import("./routes/ChannelsPage").then((m) => ({ default: m.ProvidersPage })));
const EventsPage = lazyPage(() => import("./routes/EventsPage").then((m) => ({ default: m.EventsPage })));
const LivePage = lazyPage(() => import("./routes/LivePage").then((m) => ({ default: m.LivePage })));
const ModelDetailPage = lazyPage(() => import("./routes/ModelDetailPage").then((m) => ({ default: m.ModelDetailPage })));
const ModelsPage = lazyPage(() => import("./routes/ModelsPage").then((m) => ({ default: m.ModelsPage })));
const QualityPage = lazyPage(() => import("./routes/QualityPage").then((m) => ({ default: m.QualityPage })));
const SessionDetailPage = lazyPage(() => import("./routes/SessionDetailPage").then((m) => ({ default: m.SessionDetailPage })));
const SystemPage = lazyPage(() => import("./routes/SystemPage").then((m) => ({ default: m.SystemPage })));
const TraceDetailPage = lazyPage(() => import("./routes/TraceDetailPage").then((m) => ({ default: m.TraceDetailPage })));
const TrafficPage = lazyPage(() => import("./routes/TrafficPage").then((m) => ({ default: m.TrafficPage })));
const UpstreamDetailPage = lazyPage(() => import("./routes/UpstreamDetailPage").then((m) => ({ default: m.UpstreamDetailPage })));
const AboutPage = lazyPage(() => import("./routes/AboutPage").then((m) => ({ default: m.AboutPage })));
const PluginsPage = lazyPage(() => import("./routes/PluginsPage").then((m) => ({ default: m.PluginsPage })));

function App() {
  const { t } = useI18n();
  const location = useLocation();
  const [auth, setAuth] = useState({ loading: true, required: false, authorized: false, error: "", user: null });
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");

  useEffect(() => {
    clearLegacyMonitorToken();
    let cancelled = false;

    async function resolveAuth() {
      try {
        const status = await requestJSON(apiPaths.authStatus);
        if (!status.auth_required) {
          if (!cancelled) {
            setAuth({ loading: false, required: false, authorized: true, error: "", user: { username: "local", role: "local", scope: "all" } });
          }
          return;
        }
        try {
          await requestJSON(apiPaths.authCheck);
          const user = await requestJSON(apiPaths.authMe).catch(() => null);
          if (!cancelled) {
            setAuth({ loading: false, required: true, authorized: true, error: "", user });
          }
        } catch {
          if (!cancelled) {
            setAuth({ loading: false, required: true, authorized: false, error: t("auth.invalidToken"), user: null });
          }
        }
      } catch (error) {
        if (!cancelled) {
          setAuth({ loading: false, required: true, authorized: false, error: error.message || t("auth.verifyFailed"), user: null });
        }
      }
    }

    resolveAuth();
    return () => {
      cancelled = true;
    };
  }, [t]);

  const submitToken = async (event) => {
    event.preventDefault();
    if (username.trim() && password) {
      try {
        const user = await loginMonitor({ username, password });
        setAuth({ loading: false, required: true, authorized: true, error: "", user });
        setPassword("");
      } catch {
        setAuth({ loading: false, required: true, authorized: false, error: t("auth.invalidCredentials"), user: null });
      }
      return;
    }
    setAuth({ loading: false, required: true, authorized: false, error: t("auth.enterCredentials"), user: null });
  };

  const logout = async () => {
    try {
      await logoutMonitor();
      setAuth({ loading: false, required: true, authorized: false, error: t("auth.signedOut"), user: null });
    } catch (error) {
      toast.error(error.message || t("common.actionFailed"));
    }
  };

  if (auth.loading) {
    return <div className="auth-screen"><div className="auth-panel"><p className="eyebrow">{t("auth.eyebrow")}</p><h1>{t("auth.checking")}</h1></div></div>;
  }

  if (auth.required && !auth.authorized) {
    return (
      <div className="auth-screen">
        <form className="auth-panel" onSubmit={submitToken}>
          <p className="eyebrow">{t("auth.eyebrow")}</p>
          <h1>{t("auth.signInTitle")}</h1>
          <label htmlFor="monitor-username">{t("auth.username")}</label>
          <Input id="monitor-username" type="text" autoComplete="username" value={username} onChange={(event) => setUsername(event.target.value)} autoFocus />
          <label htmlFor="monitor-password">{t("auth.password")}</label>
          <Input id="monitor-password" type="password" autoComplete="current-password" value={password} onChange={(event) => setPassword(event.target.value)} />
          {auth.error ? <p className="auth-error">{auth.error}</p> : null}
          <Button variant="primary" type="submit">{t("auth.signIn")}</Button>
        </form>
      </div>
    );
  }

  return (
    // Inside the authenticated branch on purpose: an unauthenticated console has
    // nothing to subscribe to, and the socket's token comes from the login.
    <RealtimeProvider>
      <AppShell user={auth.user} onLogout={logout}>
        <MonitorErrorBoundary key={location.pathname}>
        <Suspense fallback={<RouteLoading />}>
        <Routes>
          {/* 实时 is the first destination. /overview was the page it replaced,
              so the old address redirects with `replace` and keeps its query
              string: a bookmark that named a window still lands on that window,
              and the back button is not trapped in a redirect loop. */}
          <Route path="/" element={<Navigate to="/live" replace />} />
          <Route path="/live" element={<LivePage />} />
          <Route path="/overview" element={<LegacyRedirect to="/live" />} />

          <Route path="/traces" element={<TrafficPage />} />
          <Route path="/traces/:traceID" element={<TraceDetailPage />} />
          <Route path="/sessions/:sessionID" element={<SessionDetailPage />} />
          <Route path="/events" element={<EventsPage />} />
          <Route path="/audit" element={<QualityPage />} />

          {/* /channels is canonical. The page component is still named after the
              stored record (a channel is the provider) and so is its module. */}
          <Route path="/channels" element={<ProvidersPage />} />
          <Route path="/channels/:channelID" element={<ProviderDetailPage />} />
          <Route path="/models" element={<ModelsPage />} />
          <Route path="/models/:model" element={<ModelDetailPage />} />
          <Route path="/plugins" element={<PluginsPage />} />
          <Route path="/connect" element={<AccessPage />} />

          <Route path="/system" element={<SystemPage />} />
          <Route path="/about" element={<AboutPage />} />
          <Route path="/upstreams/:upstreamID" element={<UpstreamDetailPage />} />

          {/* Pre-redesign addresses. Everything below redirects, preserving the
              query string, so bookmarks, external links and the trace detail
              "back" links keep working. */}
          <Route path="/requests" element={<LegacyRedirect to="/traces" />} />
          <Route path="/sessions" element={<LegacyRedirect to="/traces" tab="sessions" />} />
          <Route path="/analysis" element={<LegacyRedirect to="/audit" tab="analysis" />} />
          <Route path="/tokens" element={<LegacyRedirect to="/connect" tab="tokens" />} />
          {/* The channel page used to be /providers, and the routing settings
              and inspector it now owns were a standalone /routing page. Both
              redirect with their query string, so an old bookmark that names a
              window (or an old tab) still lands somewhere sensible. */}
          <Route path="/providers" element={<LegacyRedirect to="/channels" />} />
          <Route path="/providers/:providerID" element={<LegacyRedirect to="/channels/:providerID" />} />
          <Route path="/routing" element={<LegacyRedirect to="/channels" />} />
          <Route path="*" element={<Navigate to="/live" replace />} />
        </Routes>
        </Suspense>
        </MonitorErrorBoundary>
      </AppShell>
    </RealtimeProvider>
  );
}

// The fallback for the one lazily loaded route. It reuses the page shell so a
// slow chunk is a moment of "loading", not a layout jump.
function RouteLoading() {
  const { t } = useI18n();
  return (
    <div className="w-full px-[var(--page-pad-x)] pb-10">
      <p className="text-sm text-muted-foreground">{t("system.loading")}</p>
    </div>
  );
}

// Tab state lives in the query string, so a redirect to a merged page has to
// carry both the original parameters and the tab that replaces the old page.
function LegacyRedirect({ to, tab }) {
  const location = useLocation();
  const params = useParams();
  const path = Object.entries(params).reduce(
    (resolved, [key, value]) => resolved.replace(`:${key}`, encodeURIComponent(value ?? "")),
    to,
  );
  const search = new URLSearchParams(location.search);
  if (tab) {
    search.set("tab", tab);
  }
  const query = search.toString();
  return <Navigate to={query ? `${path}?${query}` : path} replace />;
}

class MonitorErrorBoundary extends React.Component {
  constructor(props) {
    super(props);
    this.state = { error: null };
  }

  static getDerivedStateFromError(error) {
    return { error };
  }

  componentDidCatch(error) {
    console.error("Monitor page render failed", error);
  }

  render() {
    if (this.state.error) {
      return (
        <div className="w-full px-[var(--page-pad-x)] pb-10">
          <Surface as="section" className="p-5">
            <h2 className="text-base font-semibold text-foreground">Unable to render this page</h2>
            <p className="mt-2 text-sm text-danger">{this.state.error.message || "The monitor UI hit a rendering error."}</p>
          </Surface>
        </div>
      );
    }
    return this.props.children;
  }
}

export default App;
