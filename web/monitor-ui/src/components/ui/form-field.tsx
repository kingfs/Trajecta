import React from "react";
import { cn } from "../../lib/utils";

/*
 * The console form field: label, one control, and one message line.
 *
 * The three forms it replaces each carried their own half-correct version of
 * this: a `<label>` sometimes pointed at the wrong id, help text was never in
 * `aria-describedby`, and an error was a red span the control knew nothing
 * about. Here the wiring is done once - the control gets the id, the described
 * ids, `aria-invalid` and `aria-required` - and the caller only supplies nodes.
 *
 * The usual control is a single element that accepts `id` and ARIA attributes:
 * `Input`, a native `<select>`, `Switch`, or a `textarea`. The Radix `Select` is
 * compound (Root > Trigger), so cloning it would put the wiring on the Root,
 * which renders no DOM. That case, and any other control whose labelled element
 * is nested, uses the render-prop form and spreads the field props onto the
 * trigger. A group of radios needs a `fieldset`/`legend` and is deliberately not
 * this component either way.
 *
 * All copy (`label`, `hint`, `error`, `retryLabel` elsewhere) comes from the
 * caller, because the kit has no locale namespace of its own.
 */
export type FormFieldProps = {
  /** Overrides the generated control id. The label follows it either way. */
  id?: string;
  label: React.ReactNode;
  hint?: React.ReactNode;
  /** Shown instead of `hint`; also marks the control invalid. */
  error?: React.ReactNode;
  required?: boolean;
  className?: string;
  labelClassName?: string;
  children:
    | React.ReactElement<Record<string, unknown>>
    | ((control: FormFieldControlProps) => React.ReactNode);
};

/** The wiring a render-prop control must put on its labelled element. */
export type FormFieldControlProps = {
  id: string;
  "aria-describedby"?: string;
  "aria-invalid"?: true;
  "aria-required"?: true;
};

export function FormField({
  id,
  label,
  hint,
  error,
  required = false,
  className,
  labelClassName,
  children,
}: FormFieldProps) {
  const generatedId = React.useId();
  const childId =
    typeof children === "function" ? undefined : (children.props.id as string | undefined);
  const controlId = id ?? childId ?? generatedId;
  const hintId = `${controlId}-hint`;
  const errorId = `${controlId}-error`;

  // Only ids that are actually rendered may be in `aria-describedby`: a hint
  // replaced by an error must not leave a dangling reference behind.
  const childDescribedBy =
    typeof children === "function" ? undefined : (children.props["aria-describedby"] as string | undefined);
  const describedBy = [
    childDescribedBy,
    error ? errorId : hint ? hintId : undefined,
  ]
    .filter(Boolean)
    .join(" ");

  const fieldProps = {
    id: controlId,
    "aria-describedby": describedBy || undefined,
    ...(error ? { "aria-invalid": true as const } : {}),
    ...(required ? { "aria-required": true as const } : {}),
  } satisfies FormFieldControlProps;

  const control =
    typeof children === "function"
      ? children(fieldProps)
      : React.cloneElement(children, {
          ...fieldProps,
          "aria-invalid": error ? true : children.props["aria-invalid"],
        });

  return (
    <div className={cn("flex min-w-0 flex-col gap-1.5", className)}>
      <label
        htmlFor={controlId}
        className={cn("flex items-center gap-1 font-sans text-xs font-medium text-muted-foreground", labelClassName)}
      >
        {label}
        {required ? (
          <span aria-hidden="true" className="text-danger">
            *
          </span>
        ) : null}
      </label>
      {control}
      {error ? (
        <p id={errorId} role="alert" className="font-sans text-xs text-danger">
          {error}
        </p>
      ) : hint ? (
        <p id={hintId} className="font-sans text-xs text-faint">
          {hint}
        </p>
      ) : null}
    </div>
  );
}
