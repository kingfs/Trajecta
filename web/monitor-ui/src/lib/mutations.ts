import { useMutation, useQueryClient } from "@tanstack/react-query";
import type { z } from "zod";
import { toast } from "@/components/ui/sonner";
import type { JSONPayload } from "./api";
import { useI18n } from "./i18n.tsx";

/** A failed write still carries the server's JSON error body and status. */
export type WriteError = Error & { payload?: JSONPayload; status?: number };

/**
 * A write that reports itself.
 *
 * Every management write in this console used to be the same twenty lines: clear
 * the previous error, set a busy flag, `await` the request, remember not to use
 * the result after unmount, set the busy flag back, and either write a message
 * into page state or forget to. Two files carried eighteen busy flags between
 * them, and the flag had to be cleared by hand in a `finally` that some paths
 * forgot.
 *
 * `useMutation` owns the pending flag and the error, and this wrapper adds the
 * two things that were being re-implemented: the queries a write invalidates, and
 * one toast per outcome. Callers keep the part that is actually theirs, which is
 * what to do with the result.
 *
 * The members, in the order they are read:
 *
 *   - `mutationFn` is the request; usually `() => postJSON(path, payload)`.
 *   - `success` is an i18n key, or a function of the result, toasted on
 *     success. Omit it when the outcome itself decides - a request that
 *     succeeds while the job it queued reports failure reads as a failure.
 *   - `error` is an i18n key used when the failure carries no message of its
 *     own, or a function of the error when the message needs more context.
 *   - `invalidate` are query keys to refetch once the write lands.
 *   - `onSuccess` is the caller's own follow-up, run after invalidation.
 *   - `onError` is the caller's own recovery, run after the toast.
 *
 * `inputSchema` is optional: a write whose payload is already typed by a form
 * can pass its zod schema here and the hook validates before sending. The
 * schemas for the shared writes live in `lib/api/schemas.ts`; a one-off write
 * keeps its own narrow type instead of an `any` JSDoc.
 */
export type WriteMutationOptions<TData, TVariables> = {
  mutationFn: (variables: TVariables) => Promise<TData>;
  inputSchema?: z.ZodType<TVariables>;
  success?: string | ((data: TData, variables: TVariables) => string);
  error?: string | ((error: WriteError, variables: TVariables) => string);
  invalidate?: readonly (readonly unknown[])[];
  onSuccess?: (data: TData, variables: TVariables) => void;
  onError?: (error: WriteError, variables: TVariables) => void;
};

// Writes whose variables are not annotated keep the loose JSON shape: the
// callers destructure model ids and flags out of them, and typing the default
// as `void` would reject every `mutate({ ... })` with no benefit.
export function useWriteMutation<TData = JSONPayload, TVariables = JSONPayload>({
  mutationFn: send,
  inputSchema,
  success,
  error,
  invalidate = [],
  onSuccess,
  onError,
}: WriteMutationOptions<TData, TVariables>) {
  const queryClient = useQueryClient();
  const { t } = useI18n();

  // Without a schema the variables are already typed by `TVariables`; with
  // one, validation is a single boundary before the request is allowed out.
  const mutationFn = (variables: TVariables): Promise<TData> => {
    if (!inputSchema) {
      return send(variables);
    }
    const parsed = inputSchema.safeParse(variables);
    if (!parsed.success) {
      const issue = parsed.error.issues[0];
      throw new Error(`invalid write payload: ${issue?.path.map(String).join(".") || "(root)"}: ${issue?.message ?? "invalid"}`);
    }
    return send(parsed.data);
  };

  return useMutation({
    mutationFn,
    async onSuccess(data, variables) {
      if (invalidate.length > 0) {
        await Promise.all(invalidate.map((queryKey) => queryClient.invalidateQueries({ queryKey })));
      }
      if (success) {
        toast.success(typeof success === "function" ? success(data, variables) : t(success));
      }
      onSuccess?.(data, variables);
    },
    onError(err, variables) {
      // A thrown API error carries the server's message, which is more specific
      // than any dictionary entry; the key is the fallback for a bare failure.
      const message = typeof error === "function" ? error(err, variables) : err?.message || (error ? t(error) : t("common.actionFailed"));
      toast.error(message);
      onError?.(err, variables);
    },
  });
}
