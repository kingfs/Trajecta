import { Loader2 } from "lucide-react";
import { createContext, type ReactNode, useCallback, useContext, useRef, useState } from "react";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { useI18n } from "@/lib/i18n";

/*
 * Confirmation for an action that cannot be undone, as a promise.
 *
 * Nine call sites still use `window.confirm`: a native dialog with no styling,
 * no description of what exactly is about to be removed, and a button order
 * that differs between browsers. The shape that replaces it is the one those
 * call sites already have - `if (!window.confirm(message)) return;` - so the
 * migration is a one-line change:
 *
 *   const confirm = useConfirm();
 *   if (!(await confirm({ title, description, tone: "danger" }))) return;
 *
 * Pass `onConfirm` when the action is asynchronous and the dialog should stay
 * open while it runs: the confirm button shows a spinner and cannot be pressed
 * twice, and the dialog closes when the promise settles. A rejection resolves
 * the confirmation as `false` and leaves reporting the failure to the caller's
 * mutation wrapper, which already toasts the server's message.
 *
 * One dialog is rendered for the whole app, by `ConfirmDialogProvider` (mounted
 * in AppShell), so a second confirmation cannot stack on top of the first.
 */
export type ConfirmOptions = {
  title: string;
  description?: ReactNode;
  confirmLabel?: string;
  cancelLabel?: string;
  tone?: "primary" | "danger";
  onConfirm?: () => void | Promise<void>;
};

export type Confirm = (options: ConfirmOptions) => Promise<boolean>;

const ConfirmContext = createContext<Confirm | null>(null);

export function ConfirmDialogProvider({ children }: { children: ReactNode }) {
  const { t } = useI18n();
  const [options, setOptions] = useState<ConfirmOptions | null>(null);
  const [pending, setPending] = useState(false);
  const resolver = useRef<((value: boolean) => void) | null>(null);

  const settle = useCallback((value: boolean) => {
    setOptions(null);
    setPending(false);
    const resolve = resolver.current;
    resolver.current = null;
    resolve?.(value);
  }, []);

  const confirm = useCallback<Confirm>((next) => {
    // A request that arrives while another is open cancels the first, so no
    // caller is ever left awaiting a dialog that has been replaced.
    resolver.current?.(false);
    setOptions(next);
    return new Promise<boolean>((resolve) => {
      resolver.current = resolve;
    });
  }, []);

  const run = useCallback(async () => {
    if (!options?.onConfirm) {
      settle(true);
      return;
    }
    setPending(true);
    try {
      await options.onConfirm();
      settle(true);
    } catch {
      settle(false);
    }
  }, [options, settle]);

  return (
    <ConfirmContext.Provider value={confirm}>
      {children}
      <AlertDialog
        open={options !== null}
        onOpenChange={(open) => {
          if (!open && !pending) {
            settle(false);
          }
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{options?.title}</AlertDialogTitle>
            {options?.description ? <AlertDialogDescription>{options.description}</AlertDialogDescription> : null}
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={pending}>{options?.cancelLabel ?? t("common.cancel")}</AlertDialogCancel>
            <AlertDialogAction
              variant={options?.tone === "danger" ? "danger" : "primary"}
              disabled={pending}
              onClick={(event) => {
                // Radix closes an AlertDialog as soon as its action is
                // activated; an action that takes time has to close it itself.
                event.preventDefault();
                void run();
              }}
            >
              {pending ? <Loader2 className="size-4 animate-spin" aria-hidden="true" /> : null}
              {options?.confirmLabel ?? t("common.confirm")}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </ConfirmContext.Provider>
  );
}

export function useConfirm(): Confirm {
  const context = useContext(ConfirmContext);
  if (!context) {
    throw new Error("useConfirm must be used inside <ConfirmDialogProvider>");
  }
  return context;
}
