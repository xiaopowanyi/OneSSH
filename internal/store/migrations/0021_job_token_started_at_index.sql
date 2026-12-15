-- MCP job_list filters by token and orders its keyset history by start time.
CREATE INDEX IF NOT EXISTS idx_jobs_token_started_at_id
  ON jobs(token_id, started_at DESC, id DESC);
