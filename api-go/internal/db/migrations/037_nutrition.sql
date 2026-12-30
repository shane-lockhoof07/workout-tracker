-- The food diary (internal/diary.go).

-- What targets are worked out from, and who may look. No row: not set up, and
-- private.
CREATE TABLE IF NOT EXISTS nutrition_profiles (
    user_id    INT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    shared     BOOLEAN NOT NULL DEFAULT FALSE,
    data       JSONB NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- One food eaten. The phone picks the id and counts its changes in rev, so a
-- save that comes twice or late does no harm. A deleted entry stays as a row
-- for the same reason: without it, an old save would bring it back.
CREATE TABLE IF NOT EXISTS diary_entries (
    user_id    INT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    id         TEXT NOT NULL,
    rev        INT NOT NULL,
    local_date DATE NOT NULL,
    data       JSONB NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, id)
);
CREATE INDEX IF NOT EXISTS diary_entries_day ON diary_entries (user_id, local_date);

-- Foods people entered themselves. The household uses each other's; only the
-- one who entered a food changes it.
CREATE TABLE IF NOT EXISTS custom_foods (
    user_id    INT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    id         TEXT NOT NULL,
    data       JSONB NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, id)
);

-- What someone said an ingredient of a recipe is, or weighs. The household
-- shares its recipes, so the latest word on an ingredient counts for everyone.
CREATE TABLE IF NOT EXISTS food_matches (
    user_id    INT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    id         TEXT NOT NULL, -- the ingredient's name
    data       JSONB NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, id)
);

-- The last day the evening reminder was sent for.
ALTER TABLE nutrition_profiles ADD COLUMN IF NOT EXISTS reminded_on TEXT NOT NULL DEFAULT '';
