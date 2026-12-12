-- A planned session can be a benchmark test from a block (benchmarks.go):
-- test_kind names the protocol it runs. Empty for ordinary training.
ALTER TABLE planned_sessions ADD COLUMN IF NOT EXISTS test_kind TEXT;
