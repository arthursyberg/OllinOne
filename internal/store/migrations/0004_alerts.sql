-- Alerts (#25): Hub modules raise Alerts from their own state; the Hub only
-- remembers which ones an Admin has dismissed.
CREATE TABLE dismissed_alerts (
    id            text PRIMARY KEY,
    dismissed_by  text NOT NULL,
    dismissed_at  timestamptz NOT NULL DEFAULT now()
);
