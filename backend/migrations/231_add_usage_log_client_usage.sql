-- Persist the usage actually returned to the client when the Anthropic API Key
-- passthrough "usage normalization" policy rewrites it. Billing columns keep the
-- upstream values; this snapshot is for display and reconciliation only.
--
-- Nullable JSONB with no default: on PostgreSQL 11+ this is a metadata-only
-- change and does NOT rewrite the (potentially large) usage_logs table.
-- NULL means the response usage was not rewritten.
ALTER TABLE usage_logs ADD COLUMN IF NOT EXISTS client_usage JSONB;
