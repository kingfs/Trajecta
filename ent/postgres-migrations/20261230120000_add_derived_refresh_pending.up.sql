-- create "derived_refresh_pending" table
-- Durable dirty marks for whole-session derived read models (session_summaries /
-- session_projects). Written in the same transaction as the log index or
-- observation/project fact that dirtied the session; drained in batches by the
-- store worker (or synchronously by a reader when no worker is running).
CREATE TABLE "derived_refresh_pending" (
  "kind" character varying NOT NULL,
  "target_key" character varying NOT NULL,
  "revision" bigint NOT NULL DEFAULT 1,
  "attempts" bigint NOT NULL DEFAULT 0,
  "next_attempt_at" timestamptz NOT NULL,
  "last_error" text NOT NULL DEFAULT '',
  "updated_at" timestamptz NOT NULL,
  PRIMARY KEY ("kind", "target_key")
);
-- create index "derivedrefreshpending_due" to table: "derived_refresh_pending"
CREATE INDEX "derivedrefreshpending_due" ON "derived_refresh_pending" ("next_attempt_at", "target_key");
