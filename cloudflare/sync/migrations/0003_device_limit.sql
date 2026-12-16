-- Heartbeats update max_parallel. Only the operator changes the override.
ALTER TABLE devices ADD COLUMN desired_max_parallel INTEGER CHECK (desired_max_parallel > 0);
