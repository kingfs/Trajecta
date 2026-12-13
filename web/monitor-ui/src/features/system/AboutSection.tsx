import { useState } from "react";
import { InlineTag } from "@/components/patterns/badges";
import { Panel } from "@/components/patterns/panel";
import { Button } from "@/components/ui/button";
import { useJSON } from "@/hooks/useJSON";
import { apiPaths } from "@/lib/api";
import { type About, aboutSchema } from "@/lib/api/schemas";
import { useI18n } from "@/lib/i18n";
import { UpdateCheckDialog } from "./UpdateCheckDialog";

/* About, merged into the bottom of the Runtime tab (Task 3.37). */
export function AboutSection() {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  const about = useJSON<About>(apiPaths.about, [], { schema: aboutSchema });
  return (
    <Panel
      title={t("about.title")}
      actions={
        <Button variant="ghost" size="sm" onClick={() => setOpen(true)}>
          {t("about.update.check")}
        </Button>
      }
    >
      <div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
        <InlineTag tone="accent">{about.data?.version || "—"}</InlineTag>
        {about.data?.commit ? <InlineTag>{about.data.commit.slice(0, 8)}</InlineTag> : null}
        {about.data?.build_date ? <InlineTag>{about.data.build_date}</InlineTag> : null}
      </div>
      {open && about.data ? <UpdateCheckDialog about={about.data} onClose={() => setOpen(false)} /> : null}
    </Panel>
  );
}
