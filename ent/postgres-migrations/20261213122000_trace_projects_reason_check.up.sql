-- Task 1.27: trace_projects.reason is a closed enumeration for rejected rows.
-- Historical rejected values outside it are preserved in evidence and
-- normalized to 'unknown'. A declared row carries the column default '' (the
-- reason only exists for a rejection), so the CHECK is conditional on status;
-- an unconditional CHECK would break every database with declared projects and
-- reject all later declared writes.
UPDATE "trace_projects"
SET "evidence" = COALESCE("evidence", '') || ' [reason:' || COALESCE("reason", '') || ']',
    "reason" = 'unknown'
WHERE "status" = 'rejected'
  AND "reason" NOT IN ('empty', 'placeholder', 'relative', 'home_relative', 'system_root', 'unreadable', 'unknown');

ALTER TABLE "trace_projects"
	ADD CONSTRAINT "trace_projects_reason_check"
	CHECK ("status" = 'declared' OR "reason" IN ('empty', 'placeholder', 'relative', 'home_relative', 'system_root', 'unreadable', 'unknown'));
