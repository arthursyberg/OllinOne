-- Apps installed on the Hub (App Lifecycle). An App is 'installing' until
-- its install finishes; a Hub that starts with one still 'installing' was
-- stopped mid-install and rolls it back.
CREATE TABLE apps (
    id            text PRIMARY KEY,
    source        text NOT NULL,
    version       text NOT NULL,
    name          text NOT NULL,
    host          text NOT NULL UNIQUE,
    upstream      text NOT NULL,
    state         text NOT NULL CHECK (state IN ('installing', 'installed')),
    installed_at  timestamptz NOT NULL DEFAULT now()
);

-- PostgreSQL databases the Data Provisioner created for Apps. Part of App
-- Data: rows outlive the App's installation. A database is 'pending' while
-- the install that created it runs, so a failed install drops only what it
-- created.
CREATE TABLE app_databases (
    app_id      text NOT NULL,
    name        text NOT NULL,
    engine      text NOT NULL CHECK (engine IN ('postgres')),
    database    text NOT NULL UNIQUE,
    role        text NOT NULL UNIQUE,
    pending     boolean NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (app_id, name)
);

-- App roles live on the same server as the Hub's own database: no role but
-- the Hub's may connect to it, or to the server's default database.
DO $$
BEGIN
    EXECUTE format('REVOKE CONNECT, TEMPORARY ON DATABASE %I FROM PUBLIC', current_database());
    IF EXISTS (SELECT 1 FROM pg_database WHERE datname = 'postgres') THEN
        REVOKE CONNECT, TEMPORARY ON DATABASE postgres FROM PUBLIC;
    END IF;
    REVOKE CONNECT, TEMPORARY ON DATABASE template1 FROM PUBLIC;
END
$$;
