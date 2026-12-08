-- Redis databases, file storage, generated secrets and install-time
-- settings for Apps (#11).

-- Redis logical databases the Data Provisioner gave Apps on the shared
-- Valkey server, each opened only by its own ACL user. Part of App Data,
-- like app_databases: rows outlive the App's installation, and a database
-- is 'pending' while the install that created it runs. Database 0 is never
-- given out: it is where every connection starts.
CREATE TABLE app_redis_databases (
    app_id      text NOT NULL,
    name        text NOT NULL,
    db_index    integer NOT NULL UNIQUE CHECK (db_index BETWEEN 1 AND 1023),
    acl_user    text NOT NULL UNIQUE,
    pending     boolean NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (app_id, name)
);

-- File-storage areas: one Docker volume each, mounted where the App
-- Package says. Part of App Data.
CREATE TABLE app_storage (
    app_id      text NOT NULL,
    name        text NOT NULL,
    volume      text NOT NULL UNIQUE,
    pending     boolean NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (app_id, name)
);

-- Every secret the Hub generated for an App (database passwords, keys the
-- App asked for), sealed with the Hub's secrets key, which is kept outside
-- this database. Part of App Data, so a reinstalled App gets the same ones.
CREATE TABLE app_secrets (
    app_id      text NOT NULL,
    name        text NOT NULL,
    sealed      bytea NOT NULL,
    pending     boolean NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (app_id, name)
);

-- What the Admin filled in for the App's settings at install. Settings of
-- type secret are sealed like app_secrets; the others are kept as given.
-- They belong to the installation, not to App Data.
CREATE TABLE app_settings (
    app_id      text NOT NULL REFERENCES apps (id) ON DELETE CASCADE,
    key         text NOT NULL,
    value       text,
    sealed      bytea,
    CHECK ((value IS NULL) <> (sealed IS NULL)),
    PRIMARY KEY (app_id, key)
);
