import { createContext, type ReactNode, useCallback, useContext, useEffect, useMemo, useRef, useState } from "react";
import { notify } from "@/components/patterns/notify";
import { apiPaths, clearLegacyMonitorToken, loginMonitor, logoutMonitor, postJSON, requestJSON, UNAUTHORIZED_EVENT } from "@/lib/api";
import { loginInputSchema } from "@/lib/api/writeSchemas";
import { useI18n } from "@/lib/i18n";

/*
 * Who is signed in, and whether they still are.
 *
 * This state used to live inside App, which meant the only way to reach it was
 * to be App: the rail had to be handed `onLogout`, and nothing could react to a
 * session that ended while the console was open. A context is what the shell
 * actually needs - the account panel, the password dialog and the 401 signal
 * below all want to read or change the same fact from wherever they are.
 *
 * The resolution order is unchanged and is the server's contract, not ours:
 * `/api/auth/status` says whether this deployment has auth at all, and only
 * when it does does `/api/auth/check` decide whether the cookie in this browser
 * is still good; `/api/auth/me` then names the user and its failure is not
 * fatal, because a session that works without a profile is still a session.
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
  /** The sentence the login screen shows, already translated. */
  error: string;
  user: AuthUser | null;
};

export type AuthContextValue = AuthState & {
  /**
   * Sign in. Resolves to whether the console is now signed in and never
   * rejects: a rejected password is a state the login screen renders, not an
   * exception the caller has to remember to catch.
   */
  login: (username: string, password: string) => Promise<boolean>;
  /** Sign out. A logout the server refused leaves the console signed in and reports why. */
  logout: () => Promise<void>;
  /** Ask the server again; the answer replaces the whole state. */
  refresh: () => Promise<void>;
  /**
   * Change the signed-in user's password. Rejects on failure so the dialog can
   * report it through the mutation wrapper every other write uses.
   */
  changePassword: (currentPassword: string, newPassword: string) => Promise<void>;
};

const AuthContext = createContext<AuthContextValue | null>(null);

/** The pseudo-user of a deployment with no auth: there is no account to name. */
const LOCAL_USER: AuthUser = { username: "local", role: "local", scope: "all" };

export function AuthProvider({ children }: { children: ReactNode }) {
  const { t } = useI18n();
  const [state, setState] = useState<AuthState>({ loading: true, required: false, authorized: false, error: "", user: null });

  // The messages are resolved when a failure happens, not when the provider
  // mounted, so a language switch in between still reads correctly. Holding `t`
  // in a ref rather than in the callbacks' dependencies is also what keeps
  // `resolve` stable, and a stable `resolve` is what keeps the effect below to
  // one resolution per mount: a session must not be re-checked because the
  // reader changed the interface language.
  const tRef = useRef(t);
  useEffect(() => {
    tRef.current = t;
  }, [t]);

  // A resolution that lands after the provider is gone must not write state.
  // StrictMode's double mount is the case that actually happens: the first
  // effect's cleanup runs while its request is still in flight.
  const mounted = useRef(true);
  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
    };
  }, []);

  const apply = useCallback((next: AuthState) => {
    if (mounted.current) {
      setState(next);
    }
  }, []);

  const resolve = useCallback(async () => {
    const translate = tRef.current;
    try {
      const status = await requestJSON(apiPaths.authStatus);
      if (!status.auth_required) {
        apply({ loading: false, required: false, authorized: true, error: "", user: LOCAL_USER });
        return;
      }
      try {
        await requestJSON(apiPaths.authCheck);
        const user = await requestJSON(apiPaths.authMe).catch(() => null);
        apply({ loading: false, required: true, authorized: true, error: "", user });
      } catch {
        apply({ loading: false, required: true, authorized: false, error: translate("auth.invalidToken"), user: null });
      }
    } catch (error) {
      // A status read that fails is not "no auth": it is a console that cannot
      // say, and guessing either way would either lock the reader out or show
      // them a console whose every read fails.
      const message = error instanceof Error ? error.message : "";
      apply({ loading: false, required: true, authorized: false, error: message || translate("auth.verifyFailed"), user: null });
    }
  }, [apply]);

  useEffect(() => {
    clearLegacyMonitorToken();
    void resolve();
  }, [resolve]);

  // The session ended underneath the console: the cookie expired, or the server
  // was restarted with a different secret. `requestJSON` announces it once for
  // every read that comes back 401, and this is what turns those into the login
  // screen rather than a page of error states.
  useEffect(() => {
    const onUnauthorized = () => {
      setState((current) => {
        // Only a session that was signed in can expire. A 401 that arrives
        // while the login screen is already up - a rejected sign-in, or the
        // reads that were still in flight when the reader signed out - is not a
        // new fact, and must not replace the sentence they are reading. The
        // same guard keeps the very first resolution from flashing a login
        // screen before the status read has answered.
        if (!current.authorized) {
          return current;
        }
        // `required` is forced on even for a deployment that had no auth: the
        // server has just answered 401, which is the only thing that can mean.
        return { loading: false, required: true, authorized: false, error: tRef.current("common.sessionExpired"), user: null };
      });
    };
    window.addEventListener(UNAUTHORIZED_EVENT, onUnauthorized);
    return () => window.removeEventListener(UNAUTHORIZED_EVENT, onUnauthorized);
  }, []);

  const login = useCallback(
    async (username: string, password: string): Promise<boolean> => {
      const translate = tRef.current;
      const parsed = loginInputSchema.safeParse({ username, password });
      if (!parsed.success) {
        apply({ loading: false, required: true, authorized: false, error: translate("auth.enterCredentials"), user: null });
        return false;
      }
      try {
        const user = await loginMonitor(parsed.data);
        apply({ loading: false, required: true, authorized: true, error: "", user });
        return true;
      } catch {
        apply({ loading: false, required: true, authorized: false, error: translate("auth.invalidCredentials"), user: null });
        return false;
      }
    },
    [apply],
  );

  const logout = useCallback(async () => {
    try {
      await logoutMonitor();
      apply({ loading: false, required: true, authorized: false, error: tRef.current("auth.signedOut"), user: null });
    } catch (error) {
      // The session cookie is HttpOnly, so a logout the server refused is not a
      // logout: keep the console signed in and say why.
      notify.error(error instanceof Error ? error.message : tRef.current("common.actionFailed"));
    }
  }, [apply]);

  const refresh = useCallback(async () => {
    await resolve();
  }, [resolve]);

  const changePassword = useCallback(async (currentPassword: string, newPassword: string) => {
    await postJSON(apiPaths.authPassword, { current_password: currentPassword, new_password: newPassword });
  }, []);

  const value = useMemo<AuthContextValue>(
    () => ({ ...state, login, logout, refresh, changePassword }),
    [state, login, logout, refresh, changePassword],
  );

  return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>;
}

export function useAuth(): AuthContextValue {
  const value = useContext(AuthContext);
  if (!value) {
    throw new Error("useAuth must be used inside <AuthProvider>");
  }
  return value;
}
