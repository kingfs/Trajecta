import { useState } from "react";
import { Panel } from "@/components/patterns/panel";
import { Button } from "@/components/ui/button";
import type { Channel } from "@/lib/api/schemas";
import { useI18n } from "@/lib/i18n";

const PAGE = 20;

/* Block 2: the model list, paginated (Task 3.25). */
export function ChannelModels({ channel }: { channel: Channel }) {
  const { t } = useI18n();
  const [page, setPage] = useState(0);
  const models = channel.models_usage ?? [];
  const pages = Math.max(1, Math.ceil(models.length / PAGE));
  const current = Math.min(page, pages - 1);
  const visible = models.slice(current * PAGE, current * PAGE + PAGE);
  return (
    <Panel title={t("providers.models")} actions={<span className="text-xs text-muted-foreground">{models.length}</span>}>
      {visible.length === 0 ? (
        <p className="m-0 text-sm text-muted-foreground">{t("providers.noneModels")}</p>
      ) : (
        <ul className="m-0 flex list-none flex-col gap-1.5 p-0">
          {visible.map((model) => (
            <li key={model.model} className="flex min-w-0 items-center justify-between gap-3">
              <span className="truncate font-mono text-xs text-foreground">{model.model}</span>
              <span className="text-xs tabular-nums text-muted-foreground">{model.summary?.request_count ?? 0}</span>
            </li>
          ))}
        </ul>
      )}
      {pages > 1 ? (
        <div className="mt-3 flex items-center justify-between">
          <span className="text-xs text-muted-foreground">
            {current + 1} / {pages}
          </span>
          <div className="flex gap-2">
            <Button variant="default" size="sm" className="min-h-11" disabled={current === 0} onClick={() => setPage(current - 1)}>
              {t("common.previous")}
            </Button>
            <Button variant="default" size="sm" className="min-h-11" disabled={current >= pages - 1} onClick={() => setPage(current + 1)}>
              {t("common.next")}
            </Button>
          </div>
        </div>
      ) : null}
    </Panel>
  );
}
