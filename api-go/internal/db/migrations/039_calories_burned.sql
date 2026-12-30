-- What Garmin says a day burned, resting included, and the part above resting.
-- The food diary's targets follow it (internal/energy.go).
ALTER TABLE daily_metrics ADD COLUMN IF NOT EXISTS total_kcal DOUBLE PRECISION;
ALTER TABLE daily_metrics ADD COLUMN IF NOT EXISTS active_kcal DOUBLE PRECISION;
