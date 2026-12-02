-- Findings gained a fingerprint of the exact matched bytes. The audit read
-- groups the same value found in several nodes by this hash; the value itself
-- is never stored here. Existing rows keep the empty default and fall back to
-- the path/excerpt grouping key.
ALTER TABLE "trace_findings" ADD COLUMN IF NOT EXISTS "match_hash" character varying NOT NULL DEFAULT '';
