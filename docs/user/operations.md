# Operations

## Statuses

| Status | Meaning | What to do |
| --- | --- | --- |
| Pending | A new preview or commit was found. | Nothing. |
| Deploying | The stack is being started. | Nothing. |
| Running | The containers started. A message may report that the image could not be checked for updates. | |
| Waiting | No release, no such branch, no Compose file, or the image is not pushed yet. | Check CI. It is retried automatically. |
| Failed | The file was rejected, or pulling, starting, stopping or removing failed. | Read the message and the logs. It is retried every interval. |
| Stopped | Someone stopped the preview, or it is new and [waits to be started](configuration.md#new-pull-requests). | Start it when it is needed. |
| Removing | The preview was deleted or is no longer wanted. | Retried until Docker succeeds. |

A name with a link serves requests, which can be true for a failed preview: when
an update fails, containers that are already running may keep serving.

"Last update" is when the running images or the commit of the Compose file last
changed. "Source" is the commit in the repository. "Image" appears if the image
has the label `org.opencontainers.image.revision`, and tells whether it was built
from that commit.

## Actions

Every preview has these buttons on the overview page. They work at once, or after
the deployment of that preview that is already running.

| Button | Effect | Data |
| --- | --- | --- |
| Stop | Stops the containers. The preview stays stopped, also across new commits, images and restarts of Branchverse, until it is started or no longer wanted. | Kept |
| Start | Starts a stopped preview with the newest image and the latest commit Branchverse has seen. | Kept |
| Restart | Pulls the newest image and replaces all containers, even if nothing changed. | Kept |
| Delete | After confirmation, removes containers, networks and volumes. If the branch or pull request still needs a preview, the next sync creates it again from scratch, as a [new one](configuration.md#new-pull-requests). | **Deleted** |

Use **Delete** for a clean start, for example after a breaking change of the
database. A persistent preview comes back the same way; to remove one for good,
take it out of `persistent_branches`.

Only images that use `${BRANCHVERSE_APP_IMAGE}` or `${BRANCHVERSE_TAG}` are pulled
again. If a pull fails, a preview that ran before starts with the image it has,
and a message says so. A restart of a preview that is waiting or has a rejected
Compose file happens once it can be deployed.

## Timing

Every interval, Branchverse reads the repository and queues every preview. Up to
eight are worked on at a time, each of them for at most `deploy_timeout`. A slow preview delays only itself, unless eight are slow at
once.

## Refresh from CI

CI can deploy a branch as soon as it has pushed the image.

1. On the overview page, open **API key** and generate a key. It is shown once.
   Store it as a secret of your CI.
2. Let your reverse proxy pass `/api/hooks/` on the domain without its access
   control.
3. Call:

   ```sh
   curl -fsS -X POST -G -H "X-API-Key: $BRANCHVERSE_API_KEY" \
     --data-urlencode "branch=$BRANCH" https://preview.example.com/api/hooks/refresh
   ```

`branch` is the git branch name. `latest` and `edge` select these previews, and a
push to the branch behind `edge` refreshes it too. The data of the preview is
kept. Nothing happens to containers if neither the image nor the Compose file
changed. A stopped preview stays stopped.

| Status | Meaning |
| --- | --- |
| 202 | Accepted; the body lists the previews, which deploy in the background. |
| 400 | The parameter `branch` is missing. |
| 401 | The key is missing or wrong. |
| 404 | No preview belongs to the branch, for example because it has no pull request. |
| 429 | Ten wrong keys within a minute; further keys are refused until that minute has passed. |
| 502 | GitHub cannot be read. |

There is one key, which can refresh every preview. Generating a new one or
revoking it stops the old one at once. Deployments that are waiting when
Branchverse stops are dropped; the next sync catches up.

## Health

`GET /healthz` answers on the domain and on `localhost` or a loopback address,
such as `127.0.0.1`. The image has no container health check, so let your
monitoring or proxy request this address. A request to another name, such as
`branchverse:8080`, must send one of those as its `Host` header. Logs are JSON
lines on standard output.

## Backup and restore

The data directory records the state of the previews and the hash of the API key.
Its rendered Compose files contain the
[shared variables](configuration.md#shared-variables) that previews use, so
protect the backup like a secret. Copy the directory while Branchverse is
stopped, and keep a copy of the `config` directory, which contains secrets:

```sh
docker compose stop branchverse
docker run --rm -v branchverse_data:/data:ro -v "$PWD:/backup" busybox \
  tar -C /data -czf /backup/branchverse-data.tar.gz .
docker compose start branchverse
```

Restore:

```sh
docker compose stop branchverse
docker run --rm -v branchverse_data:/data busybox find /data -mindepth 1 -delete
docker run --rm -v branchverse_data:/data -v "$PWD:/backup:ro" busybox \
  tar -C /data -xzf /backup/branchverse-data.tar.gz
docker compose start branchverse
```

Without a backup, Branchverse recreates the database from GitHub and finds the
existing stacks again by their names. A new API key is needed, and stacks of pull
requests that were closed in the meantime are not removed automatically; see
[cleaning up](#cleaning-up). With `on_new_pull_request: nothing`, the previews of
pull requests count as new and are stopped until you start them again.

**Data inside previews is not backed up.**

## Upgrade

```sh
docker compose pull && docker compose up -d
```

Database migrations run at start. Back up first; downgrading a migrated database
is not supported. Previews keep running during the upgrade, but their addresses
are unavailable until Branchverse has reconnected to them.

## Cleaning up

At most once an hour, Branchverse deletes every image that no
container uses and that was **built** longer ago than `image_cleanup_after`. The
age counts from the build, not from the last use, so a replaced image of an old
build is deleted at the next cleanup. This affects all images on the host, which
is meant to serve Branchverse only. Set `image_cleanup_after: 0` otherwise.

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
| Branchverse restarts again and again | `docker compose logs branchverse` names the invalid settings. |
| "create configuration file: ... permission denied" | `sudo chown -R 65532 config`. |
| "read own networks" at start | The Docker socket, and `container` if the host name is customised. |
| The proxy gets "connection reset" | It must reach Branchverse through a network the container had when it started, or through the published port. Restart Branchverse after connecting it to another network. |
| An empty "404" page | No preview has this name; its pull request may have been closed. If the overview shows it too, the proxy must keep the `Host` header, and `domain` and `preview_separator` must match it. |
| "The repository cannot be read" | Token, its repository access and expiry, rate limit. Nothing is removed while this lasts. |
| `permission denied` for the Docker socket | `DOCKER_GID` matches `stat -c %g /var/run/docker.sock`. |
| A message says `"${NAME}" is not allowed` | Add the name to the [shared variables](configuration.md#shared-variables) and restart Branchverse, or remove it from the Compose file. |
| Pulling fails with `unauthorized` or `denied` | `config/docker/config.json`, and that user 65532 can read it. |
| A preview waits although the image exists | The tag must equal the one in the message, and `image` must name the repository; a registry may answer "not found" for missing permissions. |
| "Preview not reachable" (502) | The application must listen on `0.0.0.0` and on the port in `branchverse.port`. |
| "Preview stopped" | Start it on the overview page. |
| `all predefined address pools have been fully subnetted` | See [Docker networks](setup.md#docker-networks). |
| The refresh request returns a login page | The proxy does not let `/api/hooks/` pass. |
