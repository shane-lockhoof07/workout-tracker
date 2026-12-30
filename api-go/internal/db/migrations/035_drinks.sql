-- Drinks logged from a phone's home screen or by name on the Fluid page.

-- What was drunk, as it was chosen ("Drip coffee 1.5 cups"). Empty for the
-- coaster, which only knows a volume.
ALTER TABLE fluid_intake ADD COLUMN IF NOT EXISTS label TEXT NOT NULL DEFAULT '';

-- Garmin's total for the day just before this drink was sent. Set before the
-- write, so that a write whose answer was lost can be told from one that was
-- never made, even when water is also logged in Garmin itself.
ALTER TABLE fluid_intake ADD COLUMN IF NOT EXISTS garmin_before_ml DOUBLE PRECISION;

-- How strong this person's coffee is. No row means the defaults.
CREATE TABLE IF NOT EXISTS drink_strengths (
    user_id              INT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    drip_mg_per_cup      DOUBLE PRECISION NOT NULL,
    espresso_mg_per_shot DOUBLE PRECISION NOT NULL
);
