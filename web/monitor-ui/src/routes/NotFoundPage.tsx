import { SearchX } from "lucide-react";
import { Link } from "react-router-dom";
import { Button } from "@/components/ui/button";
import { useI18n } from "@/lib/i18n";

/*
 * The catch-all route.
 *
 * Unknown addresses used to redirect silently to /overview, which made a typo
 * or a stale bookmark look like a working page. Naming the miss and offering
 * the overview keeps the reader oriented and leaves the wrong URL visible so
 * it can be corrected. The same layout as the admin refusal keeps the two
 * dead-end states visually identical.
 */
export function NotFoundPage() {
  const { t } = useI18n();

  return (
    <div data-slot="not-found" className="flex min-h-[60vh] flex-col items-center justify-center gap-2 px-6 py-12 text-center">
      <span className="mb-2 grid size-10 place-items-center rounded-full border border-border-subtle bg-card text-muted-foreground">
        <SearchX className="size-4" aria-hidden="true" />
      </span>
      <h1 className="m-0 text-base font-medium tracking-[-0.01em] text-foreground">{t("common.notFoundTitle")}</h1>
      <p className="m-0 max-w-sm text-xs leading-relaxed text-muted-foreground">{t("common.notFoundDetail")}</p>
      <Button asChild variant="ghost" className="mt-4">
        <Link to="/overview">{t("common.backToOverview")}</Link>
      </Button>
    </div>
  );
}
