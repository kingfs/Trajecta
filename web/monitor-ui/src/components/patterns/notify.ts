import { toast } from "@/components/ui/sonner";

/*
 * Toasts, named.
 *
 * sonner is the transport and stays the transport; this is the vocabulary the
 * console uses so that a call site says what it means (`notify.error`) rather
 * than which library it happens to be (`toast.error`), and so that the options
 * every toast shares have one home if they are ever needed.
 *
 * The rule about when to toast at all is the caller's and is documented on
 * useWriteMutation: a success whose effect is already visible in the row stays
 * silent, a truncated export is a warning, and every failure is an error that
 * carries the server's message.
 */
export const notify = {
  success: (message: string) => toast.success(message),
  error: (message: string) => toast.error(message),
  warning: (message: string) => toast.warning(message),
  info: (message: string) => toast.info(message),
  dismiss: (id?: string | number) => toast.dismiss(id),
};
