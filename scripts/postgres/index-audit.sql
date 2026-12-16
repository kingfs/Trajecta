-- Index audit for the application database.
--
-- A zero-use index is only a deletion candidate when the report also states the
-- statistics window, the sampling date and the instance size: a low-traffic
-- window makes every index look unused, and an index built minutes ago has no
-- samples yet.
--
-- psql -f scripts/postgres/index-audit.sql

\pset format aligned
\echo '== context =='
SELECT current_database() AS database,
       now() AS sampled_at,
       (SELECT stats_reset FROM pg_stat_database WHERE datname = current_database()) AS stats_reset,
       (SELECT count(*) FROM pg_stat_activity) AS connections,
       pg_size_pretty(pg_database_size(current_database())) AS database_size,
       (SELECT count(*) FROM pg_class WHERE relkind = 'r' AND relnamespace = 'public'::regnamespace) AS tables;

\echo '== safe_drop: zero scans, not unique, primary, exclusion or replica identity =='
SELECT schemaname,
       relname AS table_name,
       indexrelname AS index_name,
       idx_scan,
       pg_size_pretty(pg_relation_size(pg_stat_user_indexes.indexrelid)) AS index_size
FROM pg_stat_user_indexes
JOIN pg_index ON pg_index.indexrelid = pg_stat_user_indexes.indexrelid
WHERE pg_stat_user_indexes.schemaname = 'public'
  AND pg_stat_user_indexes.idx_scan = 0
  AND NOT pg_index.indisunique
  AND NOT pg_index.indisprimary
  AND NOT pg_index.indisexclusion
  AND NOT pg_index.indisreplident
ORDER BY pg_relation_size(pg_stat_user_indexes.indexrelid) DESC;

\echo '== needs_review: zero scans but unique or primary key =='
SELECT schemaname,
       relname AS table_name,
       indexrelname AS index_name,
       idx_scan,
       pg_size_pretty(pg_relation_size(pg_stat_user_indexes.indexrelid)) AS index_size,
       CASE
         WHEN pg_index.indisprimary THEN 'primary key'
         ELSE 'unique index'
       END AS reason
FROM pg_stat_user_indexes
JOIN pg_index ON pg_index.indexrelid = pg_stat_user_indexes.indexrelid
WHERE pg_stat_user_indexes.schemaname = 'public'
  AND pg_stat_user_indexes.idx_scan = 0
  AND (pg_index.indisunique OR pg_index.indisprimary)
ORDER BY pg_relation_size(pg_stat_user_indexes.indexrelid) DESC;

\echo '== baseline: indexes on logs =='
SELECT count(*) AS logs_index_count
FROM pg_indexes
WHERE schemaname = 'public' AND tablename = 'logs';
