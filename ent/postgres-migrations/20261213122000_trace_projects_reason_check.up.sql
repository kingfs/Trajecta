-- Task 1.27: trace_projects.reason is a closed enumeration. Historical values
-- outside it are preserved in evidence and normalized to 'unknown'.
UPDATE "trace_projects"
SET "evidence" = COALESCE("evidence", '') || ' [reason:' || COALESCE("reason", '') || ']',
    "reason" = 'unknown'
WHERE "status" = 'rejected'
  AND "reason" NOT IN ('empty', 'placeholder', 'relative', 'home_relative', 'system_root', 'unreadable', 'unknown');

ALTER TABLE "trace_projects"
	ADD CONSTRAINT "trace_projects_reason_check"
	CHECK ("reason" IN ('empty', 'placeholder', 'relative', 'home_relative', 'system_root', 'unreadable', 'unknown'));
