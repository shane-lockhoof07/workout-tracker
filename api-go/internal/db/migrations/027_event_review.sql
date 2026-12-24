-- How an event went, in the athlete's words (internal/event_review.go). NULL
-- means nobody has said yet, so the app asks; '' means they were asked and had
-- nothing to add. The release before this one leaves the column alone.
ALTER TABLE events ADD COLUMN IF NOT EXISTS review TEXT;
