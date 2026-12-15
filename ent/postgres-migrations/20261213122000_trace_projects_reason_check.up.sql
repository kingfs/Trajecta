-- Task 1.27: trace_projects.reason is a closed enumeration for rejected rows.
-- Historical rows are not rewritten: the constraint is NOT VALID, so an old
-- rejected reason stays exactly as it was. A declared row carries the column
-- default '' (the reason only exists for a rejection), so the CHECK is
-- conditional on status; an unconditional CHECK would break every database
-- with declared projects and reject all later declared writes.
ALTER TABLE "trace_projects"
	ADD CONSTRAINT "trace_projects_reason_check"
	CHECK ("status" = 'declared' OR "reason" IN (
		'empty', 'placeholder', 'relative', 'home_relative', 'system_root', 'unreadable', 'unknown'
	)) NOT VALID;
