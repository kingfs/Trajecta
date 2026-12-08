import React, { useMemo, useState } from "react";
import { X } from "lucide-react";
import { Badge } from "../../components/ui/badge";
import { Button } from "../../components/ui/button";
import { Dialog, DialogClose, DialogContent, DialogHeader, DialogTitle } from "../../components/ui/dialog";
import { Input } from "../../components/ui/input";
import { Surface } from "../../components/ui/surface";
import { CollapsibleCard, CodeBlock } from "../../components/common/Display";
import { EmptyState } from "../../components/common/EmptyState";
import { ToolSchemaForm } from "../../components/monitor/ToolSchemaForm";
import { useI18n } from "../../lib/i18n";
import { countSchemaParameters, parseSchemaDocument } from "../../lib/jsonSchema";
import { formatJSONValue, isSameToolName } from "../../lib/traceTools";

/*
 * The 工具 tab: one row per tool this request involved, and the two things a
 * reader can do with a row - read its definition, or read every call it
 * received.
 *
 * Both used to live in one card: the list on the left, the selected tool's
 * overview and its call arguments on the right. The right column was mostly
 * empty for the common case (a tool that was never called, or a definition that
 * is one schema), and a long transcript in it made the row tall instead of the
 * dialog tall. Each row carries its own summary now, the definition opens as a
 * modal, and the calls open as a second, wider modal with every input and the
 * output that answered it.
 *
 * The declared tools, plus any tool that was called without a recorded
 * declaration: a chat request can call a tool whose declaration the recorder
 * never captured, and the tab is named for the calls, so a reader who followed
 * a call out of the conversation must not land on an empty list.
 */
export function TraceToolsPane({ tools, toolCalls = [], toolOutputs = new Map() }) {
  const { t } = useI18n();
  const [definitionTool, setDefinitionTool] = useState(null);
  const [callsTool, setCallsTool] = useState(null);
  const [query, setQuery] = useState("");
  const callsOf = (name) => toolCalls.filter((call) => isSameToolName(call.function?.name, name));
  // The declaration arrives wrapped, flat, as an Anthropic `input_schema`, or as
  // the JSON text of any of those; the dialog reads it once and draws the form.
  const definitionSchema = useMemo(() => parseSchemaDocument(definitionTool?.parameters), [definitionTool]);

  const rows = useMemo(() => {
    const byName = new Map();
    tools.forEach((tool, index) => {
      const name = tool.name || t("traceDetail.toolFallback", { index: index + 1 });
      const key = name.trim().toLowerCase();
      if (!byName.has(key)) {
        byName.set(key, { tool: { ...tool, name }, declared: true });
      }
    });
    for (const call of toolCalls) {
      const name = call.function?.name;
      if (!name) {
        continue;
      }
      const key = String(name).trim().toLowerCase();
      if (!byName.has(key)) {
        byName.set(key, { tool: { name, type: call.type || "function", source: "", description: "", parameters: "" }, declared: false });
      }
    }
    return [...byName.values()];
  }, [tools, toolCalls, t]);

  const visible = useMemo(() => {
    const needle = query.trim().toLowerCase();
    if (!needle) {
      return rows;
    }
    return rows.filter(({ tool }) =>
      [tool.name, tool.description, tool.source, tool.type].filter(Boolean).join(" ").toLowerCase().includes(needle),
    );
  }, [rows, query]);

  return (
    <>
      <Surface as="section" className="flex min-w-0 flex-col">
        <header className="flex shrink-0 flex-wrap items-center justify-between gap-3 border-b border-border-subtle px-4 py-2.5">
          <h2 className="text-sm font-semibold text-foreground">{t("traceDetail.requestTools")}</h2>
          {rows.length ? (
            <Badge>{t(rows.length === 1 ? "traceDetail.toolsCountOne" : "traceDetail.toolsCount", { count: rows.length })}</Badge>
          ) : null}
        </header>
        {/* One name is enough to find a tool in a catalog of forty, so the field
            only appears once the list is longer than a glance covers. */}
        {rows.length > 3 ? (
          <div className="border-b border-border-subtle px-4 py-2">
            <Input
              type="search"
              className="w-full max-w-sm"
              value={query}
              placeholder={t("traceDetail.filterToolsPlaceholder")}
              aria-label={t("traceDetail.filterTools")}
              onChange={(event) => setQuery(event.target.value)}
            />
          </div>
        ) : null}
        {visible.length ? (
          <ul className="flex min-w-0 flex-col divide-y divide-border-subtle">
            {visible.map(({ tool, declared }) => {
              const calls = callsOf(tool.name);
              const name = tool.name || t("traceDetail.toolFallback", { index: 1 });
              // A tool without a declaration has no definition to show, so its
              // row opens the calls instead of an empty modal.
              const openDefinition = () => (declared ? setDefinitionTool(tool) : setCallsTool(tool));
              return (
                <li key={`${name}-${declared ? "declared" : "called"}`} className="flex min-w-0 items-center gap-3 px-4 py-2.5">
                  <button
                    type="button"
                    className="flex min-w-0 flex-1 flex-col gap-1 rounded-sm text-left outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset"
                    onClick={openDefinition}
                  >
                    <span className="flex min-w-0 flex-wrap items-center gap-1.5">
                      <strong className="truncate text-sm font-semibold text-foreground">{name}</strong>
                      <Badge tone="accent">{tool.source || tool.type || t("traceDetail.toolLabel")}</Badge>
                      {declared ? null : <Badge>{t("traceDetail.undeclaredTool")}</Badge>}
                      <Badge tone={calls.length ? "success" : "default"}>
                        {calls.length
                          ? t(calls.length > 1 ? "traceDetail.toolCallCount" : "traceDetail.toolCallCountOne", { count: calls.length })
                          : t("traceDetail.notInvoked")}
                      </Badge>
                    </span>
                    <span className="truncate text-xs text-muted-foreground">
                      {declared ? tool.description || t("traceDetail.noDescription") : t("traceDetail.undeclaredToolHint")}
                    </span>
                  </button>
                  {calls.length ? (
                    <Button variant="ghost" size="sm" onClick={() => setCallsTool(tool)}>
                      {t("traceDetail.viewCalls", { count: calls.length })}
                    </Button>
                  ) : null}
                </li>
              );
            })}
          </ul>
        ) : rows.length ? (
          <EmptyState
            title={t("traceDetail.noMatchingTools")}
            detail={t("traceDetail.noMatchingToolsDetail", { query: query.trim() })}
            compact
          />
        ) : (
          <EmptyState title={t("traceDetail.noDeclaredTools")} detail={t("traceDetail.noDeclaredToolsDetail")} />
        )}
      </Surface>

      {definitionTool ? (
        <Dialog open onOpenChange={(next) => (next ? undefined : setDefinitionTool(null))}>
          <DialogContent className="max-w-2xl" aria-describedby={undefined}>
            <DialogHeader className="flex-row items-start justify-between gap-3">
              <div className="min-w-0">
                <p className="text-label font-semibold tracking-[0.08em] text-faint uppercase">{t("traceDetail.toolDefinition")}</p>
                <DialogTitle className="truncate text-base font-semibold text-foreground">{definitionTool.name}</DialogTitle>
              </div>
              <DialogClose asChild>
                <Button variant="default" size="icon" aria-label={t("traceDetail.closeToolDefinition")}>
                  <X size={14} aria-hidden="true" />
                </Button>
              </DialogClose>
            </DialogHeader>
            <div className="flex min-w-0 flex-col gap-3">
              <div className="flex flex-wrap items-center gap-1.5">
                <Badge tone="accent">{definitionTool.source || definitionTool.type || t("traceDetail.toolLabel")}</Badge>
                <Badge>{t("traceDetail.schemaParamCount", { count: countSchemaParameters(definitionSchema) })}</Badge>
              </div>
              {definitionTool.description ? (
                <p className="text-xs leading-relaxed text-muted-foreground">{definitionTool.description}</p>
              ) : null}
              {/* The declaration as the form it describes. The raw JSON Schema
                  is what the recorder stored, so it stays - folded - for the
                  keywords a form cannot draw; the form is what answers "what can
                  I pass". */}
              <ToolSchemaForm schema={definitionSchema} t={t} />
              {definitionTool.parameters ? (
                <CollapsibleCard title={t("traceDetail.schemaRaw")} subtitle={definitionTool.name} defaultOpen={false}>
                  <CodeBlock value={formatJSONValue(definitionTool.parameters)} />
                </CollapsibleCard>
              ) : null}
            </div>
          </DialogContent>
        </Dialog>
      ) : null}

      {callsTool ? (
        <Dialog open onOpenChange={(next) => (next ? undefined : setCallsTool(null))}>
          <DialogContent className="max-w-3xl" aria-describedby={undefined}>
            <DialogHeader className="flex-row items-start justify-between gap-3">
              <div className="min-w-0">
                <p className="text-label font-semibold tracking-[0.08em] text-faint uppercase">{t("traceDetail.toolCallsDialog")}</p>
                <DialogTitle className="truncate text-base font-semibold text-foreground">{callsTool.name}</DialogTitle>
              </div>
              <DialogClose asChild>
                <Button variant="default" size="icon" aria-label={t("traceDetail.closeToolCalls")}>
                  <X size={14} aria-hidden="true" />
                </Button>
              </DialogClose>
            </DialogHeader>
            <div className="flex min-w-0 flex-col gap-3">
              <div className="flex flex-wrap items-center gap-1.5">
                <Badge tone="accent">{callsTool.source || callsTool.type || t("traceDetail.toolLabel")}</Badge>
                <Badge tone="success">
                  {t(callsOf(callsTool.name).length > 1 ? "traceDetail.toolCallCount" : "traceDetail.toolCallCountOne", {
                    count: callsOf(callsTool.name).length,
                  })}
                </Badge>
              </div>
              <div className="flex min-w-0 flex-col gap-3">
                {callsOf(callsTool.name).map((call, index) => {
                  const output = call.id ? toolOutputs.get(call.id) : null;
                  return (
                    <article
                      key={`${call.id || call.function?.name}-${index}`}
                      className="flex min-w-0 flex-col gap-2 rounded-md border border-border-subtle bg-secondary/40 p-3"
                    >
                      <div className="flex flex-wrap items-baseline justify-between gap-2">
                        <div className="text-xs font-semibold text-foreground">{call.function?.name || t("traceDetail.toolLabel")}</div>
                        {call.id ? <span className="font-mono text-label text-faint">{t("traceDetail.callID", { id: call.id })}</span> : null}
                      </div>
                      <div className="flex min-w-0 flex-col gap-1">
                        <div className="text-label font-semibold tracking-[0.08em] text-faint uppercase">{t("traceDetail.callInput")}</div>
                        <CodeBlock value={formatJSONValue(call.function?.arguments)} />
                      </div>
                      <div className="flex min-w-0 flex-col gap-1">
                        <div className="text-label font-semibold tracking-[0.08em] text-faint uppercase">{t("traceDetail.callOutput")}</div>
                        {output?.content ? (
                          <CodeBlock value={output.content} />
                        ) : (
                          <p className="text-xs text-faint">{t("traceDetail.noCallOutput")}</p>
                        )}
                      </div>
                    </article>
                  );
                })}
              </div>
            </div>
          </DialogContent>
        </Dialog>
      ) : null}
    </>
  );
}
