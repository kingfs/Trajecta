import { useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { toast } from "@/components/ui/sonner";
import type { JSONPayload } from "../lib/api";
import { detectorPluginToggleInputSchema } from "../lib/api/writeSchemas.ts";
import { apiPaths, patchJSON } from "../lib/api.ts";
import { useI18n } from "../lib/i18n.tsx";
import { useWriteMutation, type WriteError } from "../lib/mutations.ts";

/**
 * The enable/disable interaction shared by the detection-plugin page and the
 * XIR structure map's plugin rail.
 *
 * Both screens write the same PATCH and both must honour the same two answers:
 * a 409 `plugin_in_use` carries the stand-in mapping count and needs the force
 * confirmation, and a 400 `plugin_builtin` means the capability cannot be
 * switched off at all. Keeping one hook for the flow is what keeps an
 * always-on plugin from rendering a switch in one screen and a badge in the
 * other.
 */
export function useDetectorPluginToggle() {
  const { t } = useI18n();
  const queryClient = useQueryClient();
  const [busyID, setBusyID] = useState("");
  const [conflict, setConflict] = useState<{ plugin: JSONPayload; mappingCount: number } | null>(null);

  const invalidateCatalog = () => {
    queryClient.invalidateQueries({ queryKey: ["GET", apiPaths.detectorPlugins] });
  };

  const enable = useWriteMutation({
    mutationFn: (item) => patchJSON(apiPaths.detectorPlugin(item.id), { enabled: true }),
    inputSchema: detectorPluginToggleInputSchema,
    success: "plugins.enabledToast",
    invalidate: [["GET", apiPaths.detectorPlugins]],
  });

  const requestDisable = async (item: JSONPayload, force: JSONPayload) => {
    // The plain async path applies the same contract explicitly: a bad id must
    // fail before the PATCH instead of surfacing as a 404 from the server.
    const input = detectorPluginToggleInputSchema.parse({ id: item.id, enabled: false, force: Boolean(force) });
    setBusyID(item.id);
    try {
      await patchJSON(apiPaths.detectorPlugin(input.id), { enabled: false, force: input.force });
      toast.success(t("plugins.disabledToast"));
      setConflict(null);
      invalidateCatalog();
    } catch (err) {
      const apiError = err as WriteError;
      if (apiError?.status === 409 && apiError?.payload?.error === "plugin_in_use") {
        setConflict({ plugin: item, mappingCount: apiError.payload.mapping_count || 0 });
      } else {
        // The server's message explains why (e.g. plugin_builtin); the error
        // code alone would leave the reader without a reason.
        toast.error(apiError?.payload?.message || apiError?.message || t("common.actionFailed"));
      }
    } finally {
      setBusyID("");
    }
  };

  const onToggle = (item: JSONPayload, next: JSONPayload) => {
    if (next) {
      enable.mutate(item);
      return;
    }
    requestDisable(item, false);
  };

  return { busyID, conflict, setConflict, enable, requestDisable, onToggle };
}
