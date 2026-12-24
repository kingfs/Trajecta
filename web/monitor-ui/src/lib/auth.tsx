import { createContext, type ReactNode, useCallback, useContext, useEffect, useMemo, useRef, useState } from "react";
import { notify } from "@/components/patterns/notify";
import { apiPaths, clearLegacyMonitorToken, loginMonitor, logoutMonitor, postJSON, requestJSON, UNAUTHORIZED_EVENT } from "@/lib/api";
import { ApiError } from "@/lib/api/errors";
import { loginInputSchema } from "@/lib/api/writeSchemas";
import { useI18n } from "@/lib/i18n";

/*
 * Who is signed in, and whether they still are.
 *
 * `/api/auth/status` reports whether this deployment requires auth. A 401 from
 * `/api/auth/check` on that first resolution is simply "no session yet", not an
 * error to show a new reader. Once a session has been established, the same 401
 * means it ended; that is the only transition that replaces the console with the
 * sign-in screen.
 *
 * Transient verification failures never revoke client state. A 5xx or network
 * error says the server could not answer, not that the cookie is invalid.
 */

/** The fields the console reads off a signed-in user. */
export type AuthUser = {
  username?: string;
  role?: string;
  scope?: string;
};

export type AuthState = {
  /** The first resolution has not answered yet; nothing is known. */
  loading: boolean;
  /** This deployment has auth enabled, so a sign-in is what stands between the reader and the console. */
  required: boolean;
  /** The browser holds a session the server accepts. */
  authorized: boolean;
  /** A localized, actionable sentence for the sign-in screen; empty on a normal landing. */
  error: string;
  user: AuthUser | null;
};

export type AuthContextValue = AuthState & {
  /**
   * Sign in. Resolves to whether the console is now signed in and never
   * rejects: rejected credentials, a browser that dropped the cookie and a
   * temporarily unavailable server are states the sign-in screen renders.
   */
  login: (username: string, password: string) => Promise<boolean>;
  /** Sign out. A logout the server refused leaves the console signed in and reports why. */
  logout: () => Promise<void>;
  /** Ask the server again; the answer replaces the whole state. */
  refresh: () => Promise<void>;
  /**
   * Re-check a live session after a transport closes. An explicit 401 ends it;
   * a network or server failure leaves the current screen alone.
   */
  revalidate: () => Promise<void>;
  /**
   * Change the signed-in user's password. Rejects on failure so the dialog can
   * report it through the mutation wrapper every other write uses.
   */
  changePassword: (currentPassword: string, newPassword: string) => Promise<void>;
};

const AuthContext = createContext<AuthContextValue | null>(null);

/** The pseudo-user of a deployment with no auth: there is no account to name. */
const LOCAL_USER: AuthUser = { username: "local", role: "local", scope: "all" };

function isUnauthorized(error: unknown): boolean {
  return error instanceof ApiError && error.status === 401;
}

export function AuthProvider({ children }: { children: ReactNode }) {
  const { t } = useI18n();
  const [state, setState] = useState<AuthState>({ loading: true, required: false, authorized: false, error: "", user: null });

  // The messages are resolved when a failure happens, not when the provider
  // mounted, so a language switch in between still reads correctly. Holding `t`
  // in a ref rather than in the callbacks' dependencies keeps them stable.
  const tRef = useRef(t);
  useEffect(() => {
    tRef.current = t;
  }, [t]);

  const mounted = useRef(true);
  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
    };
  }, []);

  // Async checks can overlap a sign-in, sign-out or a later re-check. Only the
  // newest resolution may write state, so a stale 200 cannot undo a logout and
  // a stale 401 cannot undo a fresh login.
  const generation = useRef(0);
  const authorized = useRef(false);
  const currentUser = useRef<AuthUser | null>(null);
  const endingSession = useRef(false);
  const applyFor = useCallback((request: number, next: AuthState) => {
    if (mounted.current && generation.current === request) {
      authorized.current = next.authorized;
      currentUser.current = next.user;
      setState(next);
    }
  }, []);

  const resolve = useCallback(async () => {
    const request = ++generation.current;
    const translate = tRef.current;
    try {
      const status = await requestJSON(apiPaths.authStatus);
      if (!status.auth_required) {
        applyFor(request, { loading: false, required: false, authorized: true, error: "", user: LOCAL_USER });
        return;
      }
      try {
        await requestJSON(apiPaths.authCheck);
        const user = await requestJSON(apiPaths.authMe).catch(() => undefined);
        applyFor(request, {
          loading: false,
          required: true,
          authorized: true,
          error: "",
          user: user === undefined ? currentUser.current : user,
        });
      } catch (error) {
        // No cookie on a first visit is the normal unauthenticated state. It
        // must not render "invalid token" before the reader has tried anything.
        applyFor(request, {
          loading: false,
          required: true,
          authorized: false,
          error: isUnauthorized(error) ? "" : translate("auth.serviceUnavailable"),
          user: null,
        });
      }
    } catch {
      applyFor(request, {
        loading: false,
        required: true,
        authorized: false,
        error: translate("auth.serviceUnavailable"),
        user: null,
      });
    }
  }, [applyFor]);

  useEffect(() => {
    clearLegacyMonitorToken();
    void resolve();
  }, [resolve]);

  useEffect(() => {
    const onUnauthorized = () => {
      // A 401 from a rejected login's follow-up /auth/me is not a previously
      // established session ending. Ignore it without cancelling that login
      // request: otherwise its own error result would be discarded as stale.
      if (!authorized.current || endingSession.current) {
        return;
      }
      generation.current++;
      authorized.current = false;
      currentUser.current = null;
      if (mounted.current) {
        setState({
          loading: false,
          required: true,
          authorized: false,
          error: tRef.current("common.sessionExpired"),
          user: null,
        });
      }
    };
    window.addEventListener(UNAUTHORIZED_EVENT, onUnauthorized);
    return () => window.removeEventListener(UNAUTHORIZED_EVENT, onUnauthorized);
  }, []);

  const revalidate = useCallback(async () => {
    // Closing the realtime socket during an explicit logout must not race the
    // logout request and resurrect or replace the session state.
    if (endingSession.current) {
      return;
    }
    const request = ++generation.current;
    try {
      const status = await requestJSON(apiPaths.authStatus);
      if (!status.auth_required) {
        applyFor(request, { loading: false, required: false, authorized: true, error: "", user: LOCAL_USER });
        return;
      }
      await requestJSON(apiPaths.authCheck);
      const user = await requestJSON(apiPaths.authMe).catch(() => undefined);
      applyFor(request, {
        loading: false,
        required: true,
        authorized: true,
        error: "",
        user: user === undefined ? currentUser.current : user,
      });
    } catch (error) {
      if (isUnauthorized(error)) {
        applyFor(request, {
          loading: false,
          required: true,
          authorized: false,
          error: tRef.current("common.sessionExpired"),
          user: null,
        });
      }
      // A transport error, 5xx or unreadable status is not evidence that the
      // session ended. Keep the console state and let the socket keep retrying.
    }
  }, [applyFor]);

  const login = useCallback(
    async (username: string, password: string): Promise<boolean> => {
      const request = ++generation.current;
      const translate = tRef.current;
      const parsed = loginInputSchema.safeParse({ username, password });
      if (!parsed.success) {
        applyFor(request, {
          loading: false,
          required: true,
          authorized: false,
          error: translate("auth.enterCredentials"),
          user: null,
        });
        return false;
      }
      try {
        const user = await loginMonitor(parsed.data);
        applyFor(request, { loading: false, required: true, authorized: true, error: "", user });
        return true;
      } catch (error) {
        const code = error instanceof ApiError ? error.code : "";
        const status = error instanceof ApiError ? error.status : 0;
        let message = translate("auth.serviceUnavailable");
        if (code === "session_not_established") {
          message = translate("auth.sessionNotEstablished");
        } else if (status === 429) {
          message = translate("auth.tooManyAttempts");
        } else if (status === 400 || status === 401) {
          message = translate("auth.invalidCredentials");
        }
        applyFor(request, { loading: false, required: true, authorized: false, error: message, user: null });
        return false;
      }
    },
    [applyFor],
  );

  const logout = useCallback(async () => {
    const request = ++generation.current;
    endingSession.current = true;
    try {
      await logoutMonitor();
      // An intentional sign-out returns to a quiet sign-in screen; there is no
      // warning to display because nothing went wrong.
      applyFor(request, { loading: false, required: true, authorized: false, error: "", user: null });
    } catch (error) {
      // The session cookie is HttpOnly, so a logout the server refused is not a
      // logout: keep the console signed in and say why.
      notify.error(error instanceof Error ? error.message : tRef.current("common.actionFailed"));
    } finally {
      endingSession.current = false;
    }
  }, [applyFor]);

  const refresh = useCallback(async () => {
    await resolve();
  }, [resolve]);

  const changePassword = useCallback(async (currentPassword: string, newPassword: string) => {
    await postJSON(apiPaths.authPassword, { current_password: currentPassword, new_password: newPassword });
  }, []);

  const value = useMemo<AuthContextValue>(
    () => ({ ...state, login, logout, refresh, revalidate, changePassword }),
    [state, login, logout, refresh, revalidate, changePassword],
  );

  return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>;
}

export function useAuth(): AuthContextValue {
  const value = useContext(AuthContext);
  if (!value) {
    throw new Error("useAuth must be used inside an AuthProvider");
  }
  return value;
}
