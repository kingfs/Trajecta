-- Task 1.27: trace_projects.reason is a closed enumeration for *rejected*
-- declarations. A declared row carries no reason (the column default is ''),
-- so the CHECK is conditional: it constrains rejected rows only. Without that
-- condition the migration fails on every installation that already has
-- declared project rows (their reason is ''), and every later declared insert
-- would violate the constraint.
--
-- Historical rejected values outside the vocabulary are preserved in evidence
-- and normalized to 'unknown'.
UPDATE "trace_projects"
SET "evidence" = COALESCE("evidence", '') || ' [reason:' || COALESCE("reason", '') || ']',
    "reason" = 'unknown'
WHERE "status" = 'rejected'
  AND "reason" NOT IN ('empty', 'placeholder', 'relative', 'home_relative', 'system_root', 'unreadable', 'unknown');

ALTER TABLE "trace_projects"
	ADD CONSTRAINT "trace_projects_reason_check"
	CHECK ("status" = 'declared' OR "reason" IN ('empty', 'placeholder', 'relative', 'home_relative', 'system_root', 'unreadable', 'unknown'));
