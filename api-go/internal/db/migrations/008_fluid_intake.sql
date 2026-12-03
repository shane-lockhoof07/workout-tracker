-- Fluid intake from the smart coaster.
--
-- One row per coaster session, not per sip. The device closes a session when
-- the mug has been idle for 30 minutes or "done" is pressed, and posts the
-- whole thing at once — so a row is "a mug of something, drunk over a while"
-- rather than an instant.
--
-- session_id is the device's own id and is UNIQUE, which is what makes the
-- POST idempotent. The coaster queues payloads in NVS and retries when WiFi
-- comes back, and it cannot tell "the server never got it" from "the reply
-- was lost" — so it will sometimes send the same session twice. Without this
-- constraint that silently double-counts the drink, and later double-pushes
-- it to Garmin, with nothing afterwards to say which rows were spurious.
CREATE TABLE IF NOT EXISTS fluid_intake (
    id           BIGSERIAL PRIMARY KEY,
    user_id      INT NOT NULL,
    -- The device's session id. Unique across devices: it is seeded from the
    -- MAC, so two coasters cannot collide.
    session_id   TEXT NOT NULL UNIQUE,
    -- 'water' or 'caffeine'. Routing depends on it: water is also pushed to
    -- Garmin's hydration log, caffeine stays here because Garmin has nowhere
    -- to put it.
    kind         TEXT NOT NULL CHECK (kind IN ('water', 'caffeine')),
    -- Where the row came from. 'coaster' today; 'manual' and 'garmin' exist
    -- so that polled Garmin hydration can land in the same table later
    -- without being mistaken for something this app measured.
    --
    -- The trap this avoids: pushing coaster water to Garmin and then polling
    -- water back from Garmin double-counts our own writes. Anything ingested
    -- from Garmin is tagged 'garmin' and excluded from the coaster total.
    source       TEXT NOT NULL DEFAULT 'coaster'
                 CHECK (source IN ('coaster', 'manual', 'garmin')),

    volume_ml    DOUBLE PRECISION NOT NULL,
    -- Raw grams as the load cell measured them, kept alongside the derived
    -- ml. If the grams-to-ml assumption or the caffeine strength turns out
    -- wrong, the measurement is still here to recompute from.
    grams        DOUBLE PRECISION,
    caffeine_mg  DOUBLE PRECISION NOT NULL DEFAULT 0,

    -- When the drinking happened, per the device's NTP-synced clock.
    started_at   TIMESTAMPTZ,
    ended_at     TIMESTAMPTZ NOT NULL,
    -- The local calendar day ended_at falls on. Denormalised because every
    -- query on this table is "today" or "per day", and deriving it in SQL
    -- would apply the server's timezone rather than the athlete's.
    local_date   DATE NOT NULL,

    -- Device telemetry, for working out whether a surprising number is real.
    sips         INT NOT NULL DEFAULT 0,
    refills      INT NOT NULL DEFAULT 0,
    duration_s   INT NOT NULL DEFAULT 0,
    drift_grams  DOUBLE PRECISION NOT NULL DEFAULT 0,
    battery_pct  INT,
    firmware     TEXT,
    -- False when the device posted without NTP. Such a row has no trustworthy
    -- timestamp, so it is recorded but excluded from daily totals rather than
    -- being stamped with arrival time and quietly attributed to the wrong day.
    clock_synced BOOLEAN NOT NULL DEFAULT TRUE,

    -- Set once the row has been pushed to Garmin, so a retry of the push does
    -- not add the same hydration twice. NULL means "not pushed yet", which is
    -- what the Garmin work will select on.
    garmin_pushed_at TIMESTAMPTZ,

    created_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- The two access patterns: "today, for this user" and "the last N days".
CREATE INDEX IF NOT EXISTS fluid_intake_user_day
    ON fluid_intake (user_id, local_date DESC);
-- Finding what still needs pushing to Garmin.
CREATE INDEX IF NOT EXISTS fluid_intake_pending_push
    ON fluid_intake (user_id, garmin_pushed_at)
    WHERE kind = 'water' AND source = 'coaster' AND garmin_pushed_at IS NULL;
