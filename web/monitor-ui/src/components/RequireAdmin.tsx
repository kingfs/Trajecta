import { Lock } from "lucide-react";
import type { ReactNode } from "react";
import { Link } from "react-router-dom";
import { Button } from "@/components/ui/button";
import { useAuth } from "@/lib/auth";
import { useI18n } from "@/lib/i18n";
import { canOpenSystemPage } from "@/lib/nav";

/*
 * Route guard for the admin pages (/system, /plugins).
 *
 * Hiding the rail entry is not enough: a bookmark, a pasted URL or an old link
 * still mounts the page, and a non-admin would then see the API's 403 as a raw
 * "failed to load" panel. The guard explains the refusal and offers the one
 * useful exit instead; the API remains the real enforcement point.
 *
 * The role check reuses the navigation model so the rail and the route can
 * never disagree about who may open these pages.
 */
export function RequireAdmin({ children }: { children: ReactNode }) {
  const { user } = useAuth();
  const { t } = useI18n();

  if (canOpenSystemPage(user ?? {})) {
    return <>{children}</>;
  }

  return (
    <div data-slot="require-admin" className="flex min-h-[60vh] flex-col items-center justify-center gap-2 px-6 py-12 text-center">
      <span className="mb-2 grid size-10 place-items-center rounded-full border border-border-subtle bg-card text-muted-foreground">
        <Lock className="size-4" aria-hidden="true" />
      </span>
      <h1 className="m-0 text-base font-medium tracking-[-0.01em] text-foreground">{t("common.adminRequiredTitle")}</h1>
      <p className="m-0 max-w-sm text-xs leading-relaxed text-muted-foreground">{t("common.adminRequiredDetail")}</p>
      <Button asChild variant="ghost" className="mt-4">
        <Link to="/overview">{t("common.backToOverview")}</Link>
      </Button>
    </div>
  );
}
