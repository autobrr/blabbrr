CREATE TABLE upload_destinations (
    id TEXT PRIMARY KEY NOT NULL,
    name TEXT NOT NULL,
    endpoint TEXT NOT NULL,
    configuration_revision TEXT NOT NULL,
    credential_revision TEXT NOT NULL,
    api_key TEXT NOT NULL
);

CREATE TABLE upload_default (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    destination TEXT NOT NULL
);
