-- Per-token policy: an optional model allow-list (JSON array, empty = every
-- model) and a requests-per-minute limit (0 = unlimited, enforced in process).
ALTER TABLE "api_tokens" ADD COLUMN IF NOT EXISTS "allowed_models" jsonb NULL, ADD COLUMN IF NOT EXISTS "rpm_limit" bigint NOT NULL DEFAULT 0;
