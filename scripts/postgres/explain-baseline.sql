-- EXPLAIN baseline for the three read paths that drive 3.40/3.41 decisions.
-- Run against a database seeded like Task 0.11 (18k traces / 180 sessions).
--
--   psql -f scripts/postgres/explain-baseline.sql
--
-- Record for each plan: scan type, rows, buffers, execution time. The numbers
-- decide whether overview_daily (3.40) or session_models (3.41) is worth
-- adding; do not add a table before reading these plans (07 §2.5).

\echo '== 1. overview, last 30 days =='
EXPLAIN (ANALYZE, BUFFERS)
SELECT count(*) AS requests,
       count(*) FILTER (WHERE status_code >= 200 AND status_code < 300) AS success,
       avg(duration_ms) AS avg_duration_ms,
       sum(total_tokens) AS total_tokens
FROM logs
WHERE recorded_at >= now() - interval '30 days'
  AND COALESCE(exchange_kind, '') IN ('', 'entry', 'proxy');

\echo '== 2. trace list, last 7 days, keyset order =='
EXPLAIN (ANALYZE, BUFFERS)
SELECT trace_id, recorded_at, model, status_code, duration_ms, total_tokens
FROM logs
WHERE recorded_at >= now() - interval '7 days'
  AND COALESCE(exchange_kind, '') IN ('', 'entry', 'proxy')
ORDER BY recorded_at DESC, trace_id DESC
LIMIT 50;

\echo '== 3. session steps, numbers half =='
EXPLAIN (ANALYZE, BUFFERS)
SELECT trace_id, recorded_at, model, status_code, duration_ms, prompt_tokens, completion_tokens, total_tokens
FROM logs
WHERE session_id = (SELECT session_id FROM logs WHERE session_id <> '' ORDER BY recorded_at DESC LIMIT 1)
ORDER BY recorded_at ASC, trace_id ASC
LIMIT 100;
