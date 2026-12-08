import { Component, type FormEvent, lazy, type ReactNode, Suspense, useState } from "react";
import { Navigate, Route, Routes, useLocation, useParams } from "react-router-dom";
import { AppShell } from "@/components/AppShell";
import { RealtimeProvider } from "@/components/RealtimeProvider";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { useAuth } from "@/lib/auth";
import { useI18n } from "@/lib/i18n";
import { AccessPage } from "@/routes/AccessPage";
import { ProviderDetailPage } from "@/routes/ChannelDetailPage";
import { ProvidersPage } from "@/routes/ChannelsPage";
import { EventsPage } from "@/routes/EventsPage";
import { ModelDetailPage } from "@/routes/ModelDetailPage";
import { ModelsPage } from "@/routes/ModelsPage";
import { OverviewPage } from "@/routes/OverviewPage";
import { QualityPage } from "@/routes/QualityPage";
import { SessionDetailPage } from "@/routes/SessionDetailPage";
import { SystemPage } from "@/routes/SystemPage";
import { TraceDetailPage } from "@/routes/TraceDetailPage";
import { TrafficPage } from "@/routes/TrafficPage";
import { UpstreamDetailPage } from "@/routes/UpstreamDetailPage";

// The About page is the only route that is not on the way to anything else, and
// it is the only one that opens the release check. Loading it on demand keeps
// the entry chunk under the size the build warns about, which is the same trade
// components/common/Charts.jsx and Display.jsx already make.
const AboutPage = lazy(() => import("@/routes/AboutPage").then((module) => ({ default: module.AboutPage })));
const PluginsPage = lazy(() => import("@/routes/PluginsPage").then((module) => ({ default: module.PluginsPage })));

/**
 * The signed-out frame: a quiet canvas with two soft brand glows behind a single
 * card. It is deliberately outside AppShell - there is no rail, no socket and no
 * page chrome until the operator is authenticated.
 */
function AuthScreen({ children }: { children: ReactNode }) {
  return (
    <div className="auth-screen relative grid min-h-screen place-items-center overflow-hidden bg-background px-4 py-10">
      <div
        aria-hidden="true"
        className="pointer-events-none absolute -top-40 left-1/2 size-[34rem] -translate-x-1/2 rounded-full bg-brand-soft blur-3xl"
      />
      <div
        aria-hidden="true"
        className="pointer-events-none absolute -right-40 -bottom-40 size-[28rem] rounded-full bg-success-soft blur-3xl"
      />
      <div className="relative z-10 w-full max-w-[400px]">{children}</div>
    </div>
  );
}

function BrandHeader() {
  return (
    <div className="mb-6 flex items-center gap-3">
      <span
        aria-hidden="true"
        className="grid size-9 place-items-center rounded-[10px] bg-[linear-gradient(150deg,color-mix(in_srgb,var(--accent-solid)_78%,white),var(--accent-solid))] text-sm font-semibold text-primary-foreground shadow-sm"
      >
        T
      </span>
      <div className="min-w-0">
        <strong className="block text-sm font-semibold tracking-[-0.01em] text-foreground">Trajecta</strong>
        <span className="block text-[11px] text-faint">LLM API record · replay · monitor</span>
      </div>
    </div>
  );
}

export default function App() {
  const { t } = useI18n();
  const location = useLocation();
  const auth = useAuth();
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    // `login` never rejects: a rejected password is a state this screen renders.
    if (await auth.login(username, password)) {
      setPassword("");
    }
  };

  if (auth.loading) {
    return (
      <AuthScreen>
        <div className="auth-panel relative w-full max-w-[400px] rounded-2xl border border-border-subtle bg-card p-7 shadow-[var(--shadow-lg)]">
          <BrandHeader />
          <p className="eyebrow text-[11px] font-semibold tracking-[0.12em] text-faint uppercase">{t("auth.eyebrow")}</p>
          <h1 className="mt-2 text-2xl font-semibold tracking-[-0.02em] text-foreground">{t("auth.checking")}</h1>
          <div className="mt-6 flex items-center gap-2 text-xs text-muted-foreground" role="status" aria-live="polite">
            <span className="size-3 animate-spin rounded-full border-2 border-border border-t-brand" aria-hidden="true" />
            {t("common.loading")}
          </div>
        </div>
      </AuthScreen>
    );
  }

  if (auth.required && !auth.authorized) {
    return (
      <AuthScreen>
        <form
          className="auth-panel relative w-full max-w-[400px] rounded-2xl border border-border-subtle bg-card p-7 shadow-[var(--shadow-lg)]"
          onSubmit={submit}
        >
          <BrandHeader />
          <p className="eyebrow text-[11px] font-semibold tracking-[0.12em] text-faint uppercase">{t("auth.eyebrow")}</p>
          <h1 className="mt-2 text-2xl font-semibold tracking-[-0.02em] text-foreground">{t("auth.signInTitle")}</h1>
          <p className="mt-2 text-sm leading-relaxed text-muted-foreground">{t("auth.signInHint")}</p>

          <div className="mt-6 flex flex-col gap-2">
            <label className="text-[11px] font-semibold tracking-[0.08em] text-faint uppercase" htmlFor="monitor-username">
              {t("auth.username")}
            </label>
            <Input
              id="monitor-username"
              type="text"
              autoComplete="username"
              className="h-10 w-full"
              value={username}
              onChange={(event) => setUsername(event.target.value)}
              autoFocus
            />
          </div>
          <div className="mt-4 flex flex-col gap-2">
            <label className="text-[11px] font-semibold tracking-[0.08em] text-faint uppercase" htmlFor="monitor-password">
              {t("auth.password")}
            </label>
            <Input
              id="monitor-password"
              type="password"
              autoComplete="current-password"
              className="h-10 w-full"
              value={password}
              onChange={(event) => setPassword(event.target.value)}
            />
          </div>
          {auth.error ? (
            <p
              className="auth-error mt-4 rounded-md border border-danger-border bg-danger-soft px-3 py-2 text-xs leading-relaxed text-danger"
              role="alert"
            >
              {auth.error}
            </p>
          ) : null}
          <Button variant="primary" type="submit" className="mt-6 h-10 w-full">
            {t("auth.signIn")}
          </Button>
          <p className="mt-5 border-t border-border-subtle pt-4 text-center text-[11px] leading-relaxed text-faint">
            {t("auth.sessionNote")}
          </p>
        </form>
      </AuthScreen>
    );
  }

  return (
    // Inside the authenticated branch on purpose: an unauthenticated console has
    // nothing to subscribe to, and the socket's token comes from the login.
    <RealtimeProvider>
      <AppShell>
        <MonitorErrorBoundary key={location.pathname}>
          <Routes>
            <Route path="/" element={<Navigate to="/overview" replace />} />
            <Route path="/overview" element={<OverviewPage />} />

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
            <Route
              path="/plugins"
              element={
                <Suspense fallback={<RouteLoading />}>
                  <PluginsPage />
                </Suspense>
              }
            />
            <Route path="/connect" element={<AccessPage />} />

            <Route path="/system" element={<SystemPage />} />
            <Route
              path="/about"
              element={
                <Suspense fallback={<RouteLoading />}>
                  <AboutPage />
                </Suspense>
              }
            />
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
            <Route path="*" element={<Navigate to="/overview" replace />} />
          </Routes>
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
    <div className="shell shell-list">
      <p className="system-note">{t("system.loading")}</p>
    </div>
  );
}

// Tab state lives in the query string, so a redirect to a merged page has to
// carry both the original parameters and the tab that replaces the old page.
function LegacyRedirect({ to, tab }: { to: string; tab?: string }) {
  const location = useLocation();
  const params = useParams();
  const path = Object.entries(params).reduce((resolved, [key, value]) => resolved.replace(`:${key}`, encodeURIComponent(value ?? "")), to);
  const search = new URLSearchParams(location.search);
  if (tab) {
    search.set("tab", tab);
  }
  const query = search.toString();
  return <Navigate to={query ? `${path}?${query}` : path} replace />;
}

type ErrorBoundaryProps = { children: ReactNode };
type ErrorBoundaryState = { error: Error | null };

class MonitorErrorBoundary extends Component<ErrorBoundaryProps, ErrorBoundaryState> {
  constructor(props: ErrorBoundaryProps) {
    super(props);
    this.state = { error: null };
  }

  static getDerivedStateFromError(error: unknown): ErrorBoundaryState {
    return { error: error instanceof Error ? error : new Error(String(error)) };
  }

  override componentDidCatch(error: unknown) {
    console.error("Monitor page render failed", error);
  }

  override render() {
    if (this.state.error) {
      return (
        <div className="shell shell-list">
          <Card as="section">
            <div className="panel-head">
              <div>
                <h2>Unable to render this page</h2>
              </div>
            </div>
            <p className="event-message">{this.state.error.message || "The monitor UI hit a rendering error."}</p>
          </Card>
        </div>
      );
    }
    return this.props.children;
  }
}
