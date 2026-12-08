-- Restrictions (#13): an App listed in app_restrictions is open only to the
-- Users listed for it in app_restriction_users; an App not listed is open
-- to every User. Keyed by App id rather than by the installation, so a
-- Restriction stays with the App's App Data when it is Uninstalled and
-- holds again if it is installed again.
CREATE TABLE app_restrictions (
    app_id      text PRIMARY KEY,
    updated_at  timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE app_restriction_users (
    app_id   text NOT NULL REFERENCES app_restrictions (app_id) ON DELETE CASCADE,
    user_id  bigint NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    PRIMARY KEY (app_id, user_id)
);
CREATE INDEX app_restriction_users_user_id ON app_restriction_users (user_id);
