-- Version-registration compatibility migration.
--
-- Some deployments were once upgraded with a parallel UI branch that recorded
-- version 20261208120000 (its `finding_triage` table). This frontend-only
-- branch does not use that table, but an already-applied version that has no
-- matching file makes the migration reader fail at startup. Registering the
-- version with a no-op keeps those databases bootable; a fresh database simply
-- gets a harmless statement and never creates an unused table.
SELECT 1;
