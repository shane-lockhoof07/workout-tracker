-- The unit each person reads fluids in, "ml" or "oz". No row means ml. Volumes
-- are always stored in ml. (037 is taken by work that is not released yet.)
CREATE TABLE IF NOT EXISTS fluid_units (
    user_id INT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    unit    TEXT NOT NULL CHECK (unit IN ('ml', 'oz'))
);
