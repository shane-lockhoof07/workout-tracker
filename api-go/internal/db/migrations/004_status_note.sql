-- Why a session ended up with the status it has, in the athlete's words.
--
-- Compliance says a session was missed; it cannot say whether that was
-- illness, a work emergency, or a plan that asked for too much. Those call
-- for different responses, and only the athlete knows which it was.
ALTER TABLE planned_sessions ADD COLUMN IF NOT EXISTS status_note TEXT;
