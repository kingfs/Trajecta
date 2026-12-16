-- EXPLAIN baseline for the three read paths that drive summary/index decisions.
-- Run against a database seeded with production-like volume (the historical
-- baseline used about 18k traces / 180 sessions).
--
--   psql -f scripts/postgres/explain-baseline.sql
--
-- Record for each plan: scan type, rows, buffers, execution time. The numbers
-- decide whether a summary table is worth adding; do not add one before
-- reading these plans.

\echo '== 1. overview, last 30 days =='
EXPLAIN (ANALYZE, BUFFERS)
SELECT count(*) AS requests,
       count(*) FILTER (WHERE status_code >= 200 AND status_code < 300 AND error_text = '') AS success,
       avg(CASE WHEN duration_ms > 0 THEN duration_ms END) AS avg_duration_ms,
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
  AND COALESCE(exchange_kind, '') IN ('', 'entry', 'proxy')
ORDER BY recorded_at DESC, trace_id DESC
LIMIT 100;
