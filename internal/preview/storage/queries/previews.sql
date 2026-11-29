-- name: ListPreviews :many
SELECT * FROM previews ORDER BY name;

-- name: GetPreview :one
SELECT * FROM previews WHERE name = ?;

-- requested is deliberately not written here.
-- name: UpsertPreview :exec
INSERT INTO previews (
    name, kind, ref, tag, commit_sha, pull_request, title, waiting, conflict,
    status, message, web_port, image_id, image_revision, deployed_commit, deployed_at_ms
) VALUES (
    ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?
)
ON CONFLICT (name) DO UPDATE SET
    kind            = excluded.kind,
    ref             = excluded.ref,
    tag             = excluded.tag,
    commit_sha      = excluded.commit_sha,
    pull_request    = excluded.pull_request,
    title           = excluded.title,
    waiting         = excluded.waiting,
    conflict        = excluded.conflict,
    status          = excluded.status,
    message         = excluded.message,
    web_port        = excluded.web_port,
    image_id        = excluded.image_id,
    image_revision  = excluded.image_revision,
    deployed_commit = excluded.deployed_commit,
    deployed_at_ms  = excluded.deployed_at_ms;

-- name: SetRequested :execrows
UPDATE previews SET requested = ? WHERE name = ?;

-- name: CompleteRestart :exec
UPDATE previews SET requested = '' WHERE name = ? AND requested = 'restart';

-- name: DeletePreview :exec
DELETE FROM previews WHERE name = ?;

-- name: AddPreview :exec
INSERT INTO previews (
    name, kind, ref, tag, commit_sha, pull_request, title, waiting, conflict,
    status, requested, message, web_port, image_id, deployed_commit, deployed_at_ms
) VALUES (
    ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, '', 0, '', '', NULL
)
ON CONFLICT (name) DO NOTHING;
