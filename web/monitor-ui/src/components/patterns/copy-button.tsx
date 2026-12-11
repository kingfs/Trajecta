import { Check, Copy } from "lucide-react";
import { useCallback, useEffect, useRef, useState } from "react";
import { Button } from "@/components/ui/button";
import { copyText } from "@/lib/clipboard";
import { useI18n } from "@/lib/i18n";
import { cn } from "@/lib/utils";
import { notify } from "./notify";

/*
 * One copy control for the whole console.
 *
 * The pages that copy something each wired the button themselves and forgot
 * the same things: that `copyText` resolves to `false` on a non-secure origin
 * when both clipboard paths are refused (a Monitor opened over plain HTTP on a
 * LAN address), and that a copy with no visible result is indistinguishable
 * from a button that does nothing. This one says so: the icon becomes a check
 * for a moment, and a refused copy is reported instead of silently dropped.
 */
export type CopyButtonProps = {
  value: string;
  /** Accessible name; defaults to the generic "copy". */
  label?: string;
  className?: string;
  size?: "sm" | "default" | "icon" | "icon-sm";
  variant?: "default" | "ghost" | "subtle";
};

export function CopyButton({ value, label, className, size = "icon-sm", variant = "default" }: CopyButtonProps) {
  const { t } = useI18n();
  const [copied, setCopied] = useState(false);
  const timer = useRef<number | undefined>(undefined);

  useEffect(
    () => () => {
      window.clearTimeout(timer.current);
    },
    [],
  );

  const copy = useCallback(async () => {
    const ok = await copyText(value);
    if (!ok) {
      notify.error(t("common.copyFailed"));
      return;
    }
    setCopied(true);
    window.clearTimeout(timer.current);
    timer.current = window.setTimeout(() => setCopied(false), 1500);
  }, [t, value]);

  return (
    <Button variant={variant} size={size} onClick={() => void copy()} aria-label={label ?? t("common.copy")} className={cn(className)}>
      {copied ? <Check className="size-3.5 text-success" aria-hidden="true" /> : <Copy className="size-3.5" aria-hidden="true" />}
      <span className="sr-only" role="status">
        {copied ? t("common.copied") : ""}
      </span>
    </Button>
  );
}
