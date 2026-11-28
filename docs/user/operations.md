# Operations

## Statuses

| Status | Meaning | What to do |
| --- | --- | --- |
| Pending | A new commit was found. | Nothing. |
| Deploying | The stack is being started. | Nothing. |
| Running | The containers started. A message may report that the image could not be checked for updates. | |
| Waiting | No release, no Compose file, or the image is not pushed yet. | Check CI. It is retried automatically. |
| Failed | The file was rejected, or pulling, starting or removing failed. | Read the message and the logs. It is retried every interval. |
| Removing | The pull request was closed. | Retried until Docker succeeds. |

A name with a link serves requests, which can be true for a failed preview: when
an update fails, containers that are already running may keep serving.

"Last update" is when the running images or the commit of the Compose file last
changed. The commit shown is the one in the repository. Branchverse cannot know
whether CI has already built an image for it.

## Timing

All previews are processed together, at most four at a time, and the next check
starts when all are done. A slow deployment therefore delays updates, closing and
resets of other previews, at most by `BRANCHVERSE_DEPLOY_TIMEOUT`.

## Reset

"Reset data" removes the containers, networks and volumes of one preview and
starts it again. For a preview that is waiting or has a rejected Compose file,
the reset happens once it can be deployed.

## Backup and restore

The database only records the state of the previews. It can be copied while the
server runs; the destination must not exist:

```sh
name=backup-$(date +%Y%m%d-%H%M%S).db
docker compose exec branchverse /usr/local/bin/branchverse backup "/data/$name"
docker compose cp "branchverse:/data/$name" ./branchverse-backup.db
```

Restore while the server is stopped:

```sh
docker compose stop branchverse
docker run --rm -v branchverse_data:/data -v "$PWD:/restore:ro" busybox sh -c \
  'rm -f /data/branchverse.db /data/branchverse.db-wal /data/branchverse.db-shm &&
   cp /restore/branchverse-backup.db /data/branchverse.db &&
   chown 65532:65532 /data/branchverse.db'
docker compose start branchverse
```

Without a backup, Branchverse recreates the database from GitHub and finds the
existing stacks again by their names. Stacks of pull requests that were closed in
the meantime are then not removed automatically; see [cleaning up](#cleaning-up).

**Data inside previews is not backed up.**

## Upgrade

```sh
docker compose pull && docker compose up -d
```

Database migrations run at start. Back up first; downgrading a migrated database
is not supported. Previews keep running during the upgrade, but their subdomains
are unavailable until Branchverse has reconnected to them in its first check.

## Cleaning up

Branchverse does not delete images. Remove unused ones regularly, for example
with a daily job (this affects every unused image on the host):

```sh
docker image prune --force --all --filter "until=168h"
```

To remove a stack by hand, or all of them when uninstalling:

```sh
docker compose ls --all                       # projects named bv-*
docker network disconnect -f bv-NAME-edge branchverse-branchverse-1
docker compose -p bv-NAME down --volumes --remove-orphans
```

Stopping or uninstalling Branchverse leaves previews running.

## Troubleshooting

| Symptom | Check |
| --- | --- |
| "The repository cannot be read" | Token, its repository access and expiry, rate limit. Nothing is removed while this lasts. |
| `permission denied` for the Docker socket | `DOCKER_GID` matches `stat -c %g /var/run/docker.sock`. |
| Pulling fails with `unauthorized` or `denied` | `docker-config/config.json`, and that user 65532 can read it. |
| A preview waits although the image exists | The image tag must equal the one shown in the message; the registry may answer "not found" for missing permissions. |
| "Preview not reachable" (502) | The application must listen on `0.0.0.0` and on the port in `branchverse.port`. |
| `all predefined address pools have been fully subnetted` | See [Docker networks](setup.md#docker-networks). |
| Subdomains show a certificate error | The certificate must cover the wildcard; see [Cloudflare](setup.md#3-cloudflare). |

Logs are JSON lines on standard output. The health endpoint `/healthz` answers on
every host that is not a preview.
