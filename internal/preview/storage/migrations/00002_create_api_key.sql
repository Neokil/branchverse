-- +goose Up
CREATE TABLE api_key (
    -- There is at most one key.
    id            INTEGER NOT NULL PRIMARY KEY CHECK (id = 1),
    hash          TEXT    NOT NULL,
    created_at_ms INTEGER NOT NULL
) STRICT;
