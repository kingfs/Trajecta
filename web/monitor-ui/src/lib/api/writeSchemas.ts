/*
 * Input contracts for Monitor writes.
 *
 * `schemas.ts` describes what the backend sends; this file describes what the
 * console sends. Keeping them apart matters because a write payload is built
 * from form state (strings from `<input>`, numbers parsed by hand) while a read
 * payload comes straight from JSON. `useWriteMutation` accepts one of these as
 * its `inputSchema` and validates before the request leaves the browser; a
 * write that is not yet wired to a form still has a named contract here rather
 * than an untyped object literal.
 */
import { z } from "./zod.ts";

/** A path id is always URL-encoded by `apiPaths`, so only the value is checked. */
const idSchema = z.union([z.string(), z.number()]).transform(String);

export const loginInputSchema = z.object({
  username: z.string().trim().min(1),
  password: z.string().min(1),
});
export type LoginInput = z.infer<typeof loginInputSchema>;

export const passwordChangeInputSchema = z.object({
  current_password: z.string().min(1),
  new_password: z.string().min(1),
});
export type PasswordChangeInput = z.infer<typeof passwordChangeInputSchema>;

export const detectorPluginToggleInputSchema = z.object({
  id: idSchema,
  enabled: z.boolean().optional(),
  force: z.boolean().optional(),
});
export type DetectorPluginToggleInput = z.infer<typeof detectorPluginToggleInputSchema>;

export const modelEnableInputSchema = z.object({
  model: z.string().min(1),
  enabled: z.boolean(),
});
export type ModelEnableInput = z.infer<typeof modelEnableInputSchema>;

export const modelDetectInputSchema = z.object({
  channel_id: idSchema,
  model: z.string().optional(),
  overwrite: z.boolean(),
});
export type ModelDetectInput = z.infer<typeof modelDetectInputSchema>;

export const modelProtocolsInputSchema = z.object({
  model: z.string().min(1),
  // The editor sends one override object per wire protocol, not a bare list of
  // names or a boolean map.
  protocols: z.record(z.string(), z.object({ enabled: z.boolean(), wire_model: z.string().optional() })),
});
export type ModelProtocolsInput = z.infer<typeof modelProtocolsInputSchema>;

export const secretSuppressionInputSchema = z.object({
  rule: z.string(),
  real: z.string().min(1),
  reason: z.string(),
});
export type SecretSuppressionInput = z.infer<typeof secretSuppressionInputSchema>;

export const projectAliasInputSchema = z.object({
  alias_key: z.string().min(1),
  canonical_key: z.string().min(1),
  canonical_root: z.string(),
  note: z.string().optional(),
});
export type ProjectAliasInput = z.infer<typeof projectAliasInputSchema>;

export const analysisBatchInputSchema = z.object({
  mode: z.literal("async"),
  limit: z.number().int().positive(),
  missing_usage: z.boolean().optional(),
  observation: z.enum(["failed", "unparsed"]).optional(),
  reparse: z.boolean().optional(),
  repair_usage: z.boolean().optional(),
  scan: z.boolean().optional(),
});
export type AnalysisBatchInput = z.infer<typeof analysisBatchInputSchema>;

/** Writes whose body is an opaque settings blob still get a shape contract. */
export const settingsWriteInputSchema = z.record(z.string(), z.unknown());
export type SettingsWriteInput = z.infer<typeof settingsWriteInputSchema>;
