-- Body weight from Garmin.
--
-- Sparse: only days with a scale reading or a manual entry have one. Nullable
-- rather than defaulted, so "no reading" and "zero" stay distinguishable —
-- a zero here would divide the ruck load factor by nothing.
ALTER TABLE daily_metrics ADD COLUMN IF NOT EXISTS weight_kg DOUBLE PRECISION;
ALTER TABLE daily_metrics ADD COLUMN IF NOT EXISTS body_fat_pct DOUBLE PRECISION;
