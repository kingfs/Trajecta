import React from "react";
import { CircleAlert, Inbox } from "lucide-react";
import { EmptyRegion } from "../ui/states";

/*
 * The one "there is nothing here" surface.
 *
 * Two things changed once the console had a rail full of destinations. A panel
 * that reported a failure and a panel that had simply not been filled in looked
 * identical - a sentence in a dashed box - so the eye had to read every one of
 * them to tell "no traffic in this window" from "the API refused". The tone now
 * picks the glyph as well as the colour, which is the same rule the rest of the
 * console follows: colour never carries meaning on its own.
 *
 * The icon is drawn only for the full-height variant. A compact state sits
 * inside a card whose heading already says what is empty, and a glyph there is
 * one more thing between the reader and the next panel.
 *
 * `action` is the way out: an empty state that says "no results" should be able
 * to offer the filter reset that would produce some. It is a slot rather than a
 * callback because the caller owns the handler and the label's translation.
 *
 * It is the kit's `EmptyRegion` underneath. The public shape here is the one the
 * pages already pass, so a page did not have to change while the primitive
 * beneath it did.
 */
export function EmptyState({ title, detail = "", tone = "default", compact = false, icon, action = null }) {
  const danger = tone === "danger";
  const glyph = icon === undefined ? (danger ? <CircleAlert size={18} aria-hidden="true" /> : <Inbox size={18} aria-hidden="true" />) : icon;

  return (
    <EmptyRegion
      title={<span className={danger ? "text-danger" : undefined}>{title}</span>}
      detail={detail ? <span className="break-words">{detail}</span> : undefined}
      action={action || undefined}
      icon={compact || !glyph ? undefined : danger ? <span className="text-danger">{glyph}</span> : glyph}
      compact={compact}
    />
  );
}
