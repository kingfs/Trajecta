import type { ModelDetail } from "@/lib/api/schemas";

/*
 * One channel row of `GET /api/models/{model}`. The schema already carries the
 * configurable columns (`display_name`, `enabled`, `upstream_model`, context and
 * output caps, `profile_*` and the tri-state `supports_*` flags); this local
 * alias only adds the optional compaction threshold the detail form writes,
 * which the shared schema leaves out.
 */
export type ModelChannel = NonNullable<ModelDetail["channels"]>[number] & {
  compact_history_item_threshold?: number;
  profile_adoption_status?: string;
  profile_source?: string;
  supports_embeddings?: boolean | null;
  supports_image?: boolean | null;
};
