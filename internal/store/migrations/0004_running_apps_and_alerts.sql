-- Running Apps day to day (App Lifecycle). stopped records that an Admin
-- stopped the App, so the Hub neither restarts it nor counts it as a
-- problem. health_check is the path the App's package declared; Apps
-- installed before it was recorded have none and show their health as
-- unknown until reinstalled.
ALTER TABLE apps
    ADD COLUMN stopped boolean NOT NULL DEFAULT false,
    ADD COLUMN health_check text;

-- Alerts: the single list of Hub problems Admins see. An Alert is open
-- while its row exists; whoever raised it clears it (deletes the row) once
-- the problem is gone. kind says what went wrong and subject what it
-- concerns (an App's id, a disk), so raising the same problem again only
-- updates its message.
CREATE TABLE alerts (
    kind       text NOT NULL,
    subject    text NOT NULL,
    message    text NOT NULL,
    raised_at  timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (kind, subject)
);
