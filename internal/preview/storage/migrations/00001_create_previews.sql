-- +goose Up
CREATE TABLE previews (
    name            TEXT    NOT NULL PRIMARY KEY,
    kind            TEXT    NOT NULL,
    ref             TEXT    NOT NULL,
    tag             TEXT    NOT NULL,
    commit_sha      TEXT    NOT NULL,
    pull_request    INTEGER NOT NULL,
    title           TEXT    NOT NULL,
    waiting         TEXT    NOT NULL,
    conflict        TEXT    NOT NULL,
    status          TEXT    NOT NULL,
    message         TEXT    NOT NULL,
    web_port        INTEGER NOT NULL,
    image_id        TEXT    NOT NULL,
    deployed_commit TEXT    NOT NULL,
    deployed_at_ms  INTEGER,
    reset_requested INTEGER NOT NULL DEFAULT 0
) STRICT;
