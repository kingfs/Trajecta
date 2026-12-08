-- Operator triage of the findings inbox.
--
-- trace_findings is derived: the parse worker and a reanalysis delete and
-- rewrite a trace's rows from the cassette, so a status column there would be
-- wiped by the next reparse. The decision is keyed by the read path's finding
-- group fingerprint instead, and deliberately has no foreign key: a fingerprint
-- whose findings are gone keeps its row, because the operator's decision
-- outlives the trace, and a later reparse that re-creates the group picks the
-- decision up again. The stored status set is read|ignored|suppressed; "open"
-- is the API verb that deletes a row and never a column value.
CREATE TABLE IF NOT EXISTS "finding_triage" (
  "fingerprint" character varying NOT NULL,
  "status" character varying NOT NULL DEFAULT 'read',
  "note" text NOT NULL DEFAULT '',
  "actor" character varying NOT NULL DEFAULT '',
  "created_at" timestamptz NOT NULL,
  "updated_at" timestamptz NOT NULL,
  PRIMARY KEY ("fingerprint")
);
