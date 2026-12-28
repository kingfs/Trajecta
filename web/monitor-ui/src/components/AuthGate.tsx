import { AlertCircle, ArrowRight, LoaderCircle } from "lucide-react";
import { type FormEvent, type ReactNode, useState } from "react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { useAuth } from "@/lib/auth";
import { useI18n } from "@/lib/i18n";

/*
 * The signed-out frame. The product mark is the only chrome: a new operator
 * needs a clear way in, not an explanation of cookies or a paragraph describing
 * what a monitor does. Feedback appears only when an attempt needs an answer;
 * an ordinary first visit is quiet.
 */
function AuthFrame({ children }: { children: ReactNode }) {
  return (
    <div className="auth-screen relative isolate flex min-h-[100dvh] items-center justify-center overflow-hidden bg-background px-4 py-10 text-foreground">
      <div
        aria-hidden="true"
        className="pointer-events-none absolute inset-x-0 top-0 h-[58vh] bg-[radial-gradient(ellipse_at_top,var(--accent-soft),transparent_68%)] opacity-80"
      />
      <div
        aria-hidden="true"
        className="pointer-events-none absolute inset-0 opacity-50 [background-image:linear-gradient(to_right,var(--border-subtle)_1px,transparent_1px),linear-gradient(to_bottom,var(--border-subtle)_1px,transparent_1px)] [background-size:56px_56px] [mask-image:linear-gradient(to_bottom,black,transparent_72%)]"
      />
      <div
        aria-hidden="true"
        className="pointer-events-none absolute inset-x-0 top-0 h-px bg-[linear-gradient(90deg,transparent,var(--accent-border),transparent)]"
      />
      <div className="relative w-full max-w-[400px]">
        <div className="mb-8 flex flex-col items-center">
          <div className="relative">
            <div aria-hidden="true" className="absolute inset-0 -z-10 rounded-[14px] bg-accent-solid opacity-30 blur-xl" />
            <span
              className="grid size-11 place-items-center rounded-[13px] border border-[color:color-mix(in_srgb,var(--accent-border)_75%,white)] bg-[linear-gradient(150deg,color-mix(in_srgb,var(--accent-solid)_72%,white),var(--accent-solid))] font-mono text-base font-semibold text-white shadow-[0_10px_28px_-10px_var(--accent-solid)]"
              aria-hidden="true"
            >
              T
            </span>
          </div>
          <div className="mt-4 flex items-center gap-2.5">
            <span className="font-mono text-[17px] font-semibold tracking-[-0.02em] text-foreground">Trajecta</span>
            <span className="rounded-full border border-border bg-secondary px-2 py-0.5 font-mono text-label font-medium tracking-[0.16em] whitespace-nowrap text-muted-foreground uppercase">
              Monitor
            </span>
          </div>
        </div>
        {children}
      </div>
    </div>
  );
}

const cardClass = "auth-panel relative overflow-hidden rounded-2xl border border-border bg-card p-6 shadow-[var(--shadow-lg)] sm:p-8";

export function AuthGate() {
  const auth = useAuth();
  const { t } = useI18n();
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [submitting, setSubmitting] = useState(false);

  if (auth.loading) {
    return (
      <AuthFrame>
        <div className={cardClass}>
          <div className="flex min-h-44 flex-col items-center justify-center gap-4" role="status" aria-live="polite">
            <span className="grid size-10 place-items-center rounded-full border border-border bg-secondary text-brand">
              <LoaderCircle className="size-4 animate-spin motion-reduce:animate-none" aria-hidden="true" />
            </span>
            <h1 className="m-0 text-base font-medium tracking-[-0.01em] text-foreground">{t("auth.checking")}</h1>
          </div>
        </div>
      </AuthFrame>
    );
  }

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (submitting) {
      return;
    }
    setSubmitting(true);
    try {
      if (await auth.login(username, password)) {
        setPassword("");
      }
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <AuthFrame>
      <form className={cardClass} onSubmit={submit}>
        <h1 className="m-0 mb-6 text-[22px] leading-tight font-semibold tracking-[-0.025em] text-foreground">{t("auth.signInTitle")}</h1>

        <div className="flex flex-col gap-1.5">
          <label className="text-[13px] font-medium text-foreground" htmlFor="monitor-username">
            {t("auth.username")}
          </label>
          <Input
            id="monitor-username"
            className="h-11 w-full rounded-[10px] border-border bg-[var(--surface-inset)] px-3.5 text-base text-foreground hover:border-border-strong sm:text-sm"
            type="text"
            autoComplete="username"
            autoCapitalize="none"
            spellCheck={false}
            autoFocus
            value={username}
            onChange={(event) => setUsername(event.target.value)}
          />
        </div>

        <div className="mt-5 flex flex-col gap-1.5">
          <label className="text-[13px] font-medium text-foreground" htmlFor="monitor-password">
            {t("auth.password")}
          </label>
          <Input
            id="monitor-password"
            className="h-11 w-full rounded-[10px] border-border bg-[var(--surface-inset)] px-3.5 text-base text-foreground hover:border-border-strong sm:text-sm"
            type="password"
            autoComplete="current-password"
            value={password}
            onChange={(event) => setPassword(event.target.value)}
          />
        </div>

        {auth.error ? (
          <div
            id="auth-error"
            className="auth-error mt-5 flex items-start gap-2.5 rounded-[10px] border border-danger-border bg-danger-soft px-3.5 py-3 text-[13px] leading-snug text-danger"
            role="alert"
          >
            <AlertCircle className="mt-px size-4 shrink-0" aria-hidden="true" />
            <span>{auth.error}</span>
          </div>
        ) : null}

        <Button
          className="mt-6 h-11 w-full rounded-[10px] text-sm font-semibold shadow-[0_10px_24px_-16px_var(--accent-solid)]"
          variant="primary"
          type="submit"
          disabled={submitting}
        >
          {submitting ? (
            <LoaderCircle className="size-4 animate-spin motion-reduce:animate-none" aria-hidden="true" />
          ) : (
            <ArrowRight className="size-4" aria-hidden="true" />
          )}
          {submitting ? t("auth.signingIn") : t("auth.signIn")}
        </Button>
      </form>
    </AuthFrame>
  );
}
