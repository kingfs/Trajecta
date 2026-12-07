import { Switch as SwitchPrimitive } from "@/components/ui/switch";

/*
 * The enabled/disabled toggle used across the provider, model and access pages.
 * It replaces the retired components/common/Controls.jsx with the same props, so the call
 * sites did not move.
 *
 * The implementation is the Radix switch primitive: a real `role="switch"` with
 * Space and Enter both toggling it, instead of a `<button>` that had to add the
 * keyboard handling itself.
 *
 * The wrapper element exists for one reason. These switches sit inside cards
 * that are react-router `<Link>`s, so a click on the switch must not navigate.
 * The hand-written version called `preventDefault` and `stopPropagation` in its
 * own onClick. Radix cannot be told that on the switch itself: it composes its
 * internal click handler with `checkForDefaultPrevented`, so a caller that
 * calls `preventDefault` first stops the toggle from happening at all. Handling
 * the click on a parent instead puts it after Radix has toggled, at which point
 * cancelling the anchor's default is exactly right.
 *
 * `contents` keeps that parent out of the layout so the switch's box, and the
 * flex row it sits in, are unchanged. It is a utility rather than an inline
 * style because that is the layer the whole migrated console is styled in, and
 * a utility outranks every legacy sheet rule whatever its specificity.
 *
 * `onChange` is still called with the next value rather than an event, and the
 * label still becomes the accessible name.
 */
export type SwitchProps = {
  checked?: boolean;
  onChange?: (next: boolean) => void;
  disabled?: boolean;
  label?: string;
  title?: string;
};

export function Switch({ checked, onChange, disabled = false, label = "", title = "" }: SwitchProps) {
  return (
    <>
      {/*
        biome-ignore lint/a11y/noStaticElementInteractions: the span is not the control - it only swallows the click that would navigate
        the parent link, and a role here would announce a second, unlabelled control next to the real switch.
      */}
      {/* biome-ignore lint/a11y/useKeyWithClickEvents: the switch inside already toggles on Space and Enter, so a key handler on the wrapper could only ever toggle it twice. */}
      <span
        className="contents"
        onClick={(event) => {
          event.preventDefault();
          event.stopPropagation();
        }}
      >
        <SwitchPrimitive
          checked={Boolean(checked)}
          disabled={disabled}
          aria-label={label || (checked ? "Enabled" : "Disabled")}
          title={title || label}
          onCheckedChange={(next) => onChange?.(next)}
        />
      </span>
    </>
  );
}
