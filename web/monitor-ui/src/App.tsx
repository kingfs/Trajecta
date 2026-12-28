import { lazy, Suspense } from "react";
import { Navigate, Route, Routes, useLocation, useParams } from "react-router-dom";
import { AppShell } from "@/components/AppShell";
import { AuthGate } from "@/components/AuthGate";
import { MonitorErrorBoundary } from "@/components/MonitorErrorBoundary";
import { RealtimeProvider } from "@/components/RealtimeProvider";
import { RequireAdmin } from "@/components/RequireAdmin";
import { useAuth } from "@/lib/auth";
import { useI18n } from "@/lib/i18n";
import { NotFoundPage } from "@/routes/NotFoundPage";

// Every page is a route, not a dependency of the shell: loading them on demand
// keeps the entry chunk to the frame, the auth screen and the router. Charts,
// markdown and the locale files are already separate chunks; this is the last
// large split and it is what makes a page edit invalidate one chunk only.
const AccessPage = lazy(() => import("@/routes/AccessPage").then((m) => ({ default: m.AccessPage })));
const RoutingPage = lazy(() => import("@/features/routing/RoutingPage").then((m) => ({ default: m.RoutingPage })));
const ProviderDetailPage = lazy(() => import("@/routes/ChannelDetailPage").then((m) => ({ default: m.ProviderDetailPage })));
const ProvidersPage = lazy(() => import("@/routes/ChannelsPage").then((m) => ({ default: m.ProvidersPage })));
const EventsPage = lazy(() => import("@/routes/EventsPage").then((m) => ({ default: m.EventsPage })));
const LivePage = lazy(() => import("@/routes/LivePage").then((m) => ({ default: m.LivePage })));
const ModelDetailPage = lazy(() => import("@/routes/ModelDetailPage").then((m) => ({ default: m.ModelDetailPage })));
const ModelsPage = lazy(() => import("@/routes/ModelsPage").then((m) => ({ default: m.ModelsPage })));
const OverviewPage = lazy(() => import("@/routes/OverviewPage").then((m) => ({ default: m.OverviewPage })));
const QualityPage = lazy(() => import("@/routes/QualityPage").then((m) => ({ default: m.QualityPage })));
const SessionDetailPage = lazy(() => import("@/routes/SessionDetailPage").then((m) => ({ default: m.SessionDetailPage })));
const SystemPage = lazy(() => import("@/routes/SystemPage").then((m) => ({ default: m.SystemPage })));
const TraceDetailPage = lazy(() => import("@/routes/TraceDetailPage").then((m) => ({ default: m.TraceDetailPage })));
const TrafficPage = lazy(() => import("@/routes/TrafficPage").then((m) => ({ default: m.TrafficPage })));
const UpstreamDetailPage = lazy(() => import("@/routes/UpstreamDetailPage").then((m) => ({ default: m.UpstreamDetailPage })));
const AboutPage = lazy(() => import("@/routes/AboutPage").then((m) => ({ default: m.AboutPage })));
const PluginsPage = lazy(() => import("@/routes/PluginsPage").then((m) => ({ default: m.PluginsPage })));

export default function App() {
  const location = useLocation();
  const auth = useAuth();

  if (auth.loading || (auth.required && !auth.authorized)) {
    return <AuthGate />;
  }

  return (
    // Inside the authenticated branch on purpose: an unauthenticated console has
    // nothing to subscribe to, and the socket's token comes from the login.
    <RealtimeProvider>
      <AppShell>
        <MonitorErrorBoundary key={location.pathname}>
          <Suspense fallback={<RouteLoading />}>
            <Routes>
              <Route path="/" element={<Navigate to="/overview" replace />} />
              <Route path="/overview" element={<OverviewPage />} />
              <Route path="/live" element={<LivePage />} />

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
              <Route path="/routing" element={<RoutingPage />} />
              <Route
                path="/plugins"
                element={
                  <RequireAdmin>
                    <PluginsPage />
                  </RequireAdmin>
                }
              />
              <Route path="/connect" element={<AccessPage />} />

              <Route
                path="/system"
                element={
                  <RequireAdmin>
                    <SystemPage />
                  </RequireAdmin>
                }
              />
              <Route path="/about" element={<AboutPage />} />
              <Route path="/upstreams/:upstreamID" element={<UpstreamDetailPage />} />

              {/* Pre-redesign addresses. Everything below redirects, preserving the
                query string, so bookmarks, external links and the trace detail
                "back" links keep working. */}
              <Route path="/requests" element={<LegacyRedirect to="/traces" />} />
              <Route path="/sessions" element={<LegacyRedirect to="/traces" tab="sessions" />} />
              <Route path="/analysis" element={<LegacyRedirect to="/audit" tab="analysis" />} />
              <Route path="/tokens" element={<LegacyRedirect to="/connect" tab="tokens" />} />
              {/* The channel page used to be /providers; it redirects with its
                query string, so an old bookmark that names a window still lands
                somewhere sensible. */}
              <Route path="/providers" element={<LegacyRedirect to="/channels" />} />
              <Route path="/providers/:providerID" element={<LegacyRedirect to="/channels/:providerID" />} />
              <Route path="*" element={<NotFoundPage />} />
            </Routes>
          </Suspense>
        </MonitorErrorBoundary>
      </AppShell>
    </RealtimeProvider>
  );
}

// The fallback for lazily loaded routes. It reuses the page shell so a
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
