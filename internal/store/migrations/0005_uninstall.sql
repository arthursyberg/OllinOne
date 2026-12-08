-- Uninstall and Purge (#12). An Uninstalled App's record leaves apps, with
-- its settings (and its sign-in client), but its App Data stays until an
-- Admin Purges it. This remembers what the App was called and when it was
-- Uninstalled, for the list of kept App Data; the row goes when the App is
-- installed again or its App Data is Purged.
CREATE TABLE uninstalled_apps (
    id              text PRIMARY KEY,
    name            text NOT NULL,
    uninstalled_at  timestamptz NOT NULL DEFAULT now()
);
