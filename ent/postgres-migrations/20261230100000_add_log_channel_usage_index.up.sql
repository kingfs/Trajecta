-- Channel usage reads resolve the channel through
-- (COALESCE(NULLIF(channel_id, ''), selected_upstream_id)); this expression
-- index serves the channel-scoped summary, trend, recent-failure and
-- per-model-detail queries without rewriting them. It must stay in step with
-- channelUsageKeySQL in internal/store/usage_analytics.go.
CREATE INDEX IF NOT EXISTS "tracelog_channel_usage_key_recorded_at" ON "logs" ((COALESCE(NULLIF(channel_id, ''), selected_upstream_id)), recorded_at);
