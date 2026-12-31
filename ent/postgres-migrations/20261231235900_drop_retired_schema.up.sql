-- Retire the remaining dead database structures.
--
-- This migration removes four groups of schema that the running code no longer
-- reads or writes:
--
--   1. "upstream_targets" and "upstream_models" were legacy runtime projections.
--      Routing now publishes an in-memory snapshot and channel probes write
--      "channel_models" / "model_catalog", so nothing reads or writes these two
--      tables. They are dropped unconditionally; keep an external backup if the
--      old projection rows are wanted for archaeology.
--   2. "channel_configs"."allow_unknown_models" was the removed unknown-model
--      switch. Transfer import still tolerates the JSON field on old bundles and
--      ignores it; the column is dropped.
--   3. "parser_versions" was write-only derived metadata. Observation saves no
--      longer write it. Dropping is safe only when the table is empty, so the
--      table is dropped only when its row count is zero; a deployment with
--      historical rows keeps the table untouched for the operator to inspect
--      or archive.
--   4. "datasets", "dataset_examples", "eval_runs", "experiment_runs" and
--      "scores" belong to the retired evaluation feature. Startup code and
--      imports no longer write them, but an old deployment may still hold user
--      data. The five tables are dropped only when every one of them is empty
--      or absent. If any table contains a single row, none are dropped and this
--      migration succeeds, leaving the old data for the operator to export and
--      remove deliberately.
--
-- A fresh database (the initial migration creates the tables and this one runs
-- immediately after) ends up without any of them.

DROP TABLE IF EXISTS "upstream_models";
DROP TABLE IF EXISTS "upstream_targets";

ALTER TABLE "channel_configs" DROP COLUMN IF EXISTS "allow_unknown_models";

-- parser_versions: drop only when empty or absent.
DO $$
DECLARE
    parser_version_rows bigint := 0;
BEGIN
    IF to_regclass('parser_versions') IS NOT NULL THEN
        EXECUTE 'SELECT count(*) FROM "parser_versions"' INTO parser_version_rows;
        IF parser_version_rows = 0 THEN
            DROP TABLE "parser_versions";
        END IF;
    END IF;
END
$$;

-- Eval tables: drop all five only when all five are empty or absent.
DO $$
DECLARE
    eval_table text;
    eval_table_rows bigint;
    eval_total_rows bigint := 0;
BEGIN
    FOREACH eval_table IN ARRAY ARRAY[
        'datasets',
        'dataset_examples',
        'eval_runs',
        'experiment_runs',
        'scores'
    ] LOOP
        IF to_regclass(eval_table) IS NOT NULL THEN
            EXECUTE format('SELECT count(*) FROM %I', eval_table) INTO eval_table_rows;
            eval_total_rows := eval_total_rows + eval_table_rows;
        END IF;
    END LOOP;
    IF eval_total_rows = 0 THEN
        DROP TABLE IF EXISTS "scores";
        DROP TABLE IF EXISTS "dataset_examples";
        DROP TABLE IF EXISTS "eval_runs";
        DROP TABLE IF EXISTS "experiment_runs";
        DROP TABLE IF EXISTS "datasets";
    END IF;
END
$$;
