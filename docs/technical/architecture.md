# Architecture

```text
browser ── reverse proxy ── Branchverse ──┬── overview page, API
CI ─────── refresh ───────┘       │       └── preview host ── preview web service
                                  ├── polls ── GitHub API
                                  └── Docker socket ── one Compose project per preview
```

One Go binary serves the frontend and API, routes preview hosts and keeps the stacks
up to date. The reverse proxy, which provides TLS and access control, is not part
of it.

## Packages

| Package | Responsibility |
| --- | --- |
| `cmd/branchverse` | The `--config` argument, wiring, shutdown. |
| `internal/preview` | Domain: which previews should exist, deployment, refresh, removal, user actions, image cleanup, API key. |
| `internal/preview/storage` | SQLite repository and migrations. |
| `internal/preview/httpapi` | The API in [`api/openapi.yaml`](../../api/openapi.yaml). |
| `internal/stack` | Validation and rendering of Compose files. |
| `internal/github` | Reads pull requests, branches, releases and files. |
| `internal/docker` | Runs the Docker CLI and Compose. |
| `internal/gateway` | Chooses overview or preview by host name; reverse proxy; refuses connections from previews. |
| `internal/config` | The configuration file and its defaults. |
| `internal/webui` | Embeds and serves the built frontend. |
| `web` | React overview page. |

## How requests reach a preview

No preview publishes a port, so all of them can use the same one.

1. The Compose file marks one service with `branchverse.port`, say `8080`.
2. Branchverse adds a network `bv-<name>-edge` to the rendered model, which only
   that service joins, with the alias `bv-<name>`.
3. After the stack has started, Branchverse connects its own container to the
   network and stores the port.
4. A request for `<name><separator><domain>` arrives, with the configured
   `preview_separator` `.` or `-`. Branchverse takes the name from the `Host`
   header, looks up the preview and forwards the request to
   `http://bv-<name>:8080`, which Docker resolves on the edge network.

The request keeps its `Host` header and receives `X-Forwarded-*` headers.
WebSocket upgrades are forwarded. A preview that has not started or has been
stopped answers 503.

### Unknown hosts

A wildcard DNS record sends every name to Branchverse, so it must not tell what
runs there. The `Host` header is checked first. A host that is neither the domain
nor an existing preview gets an empty 404 and the connection is closed, without
looking at the path, cookies or body. The exception is `/healthz` on `localhost`
and loopback addresses. If the preview cannot be looked up, the answer is an
empty 500.

This cannot look like a missing DNS record: the name has already resolved and the
connection, including TLS at the proxy, exists. Requests that are not valid HTTP
are answered by the Go server before Branchverse sees them.

## Syncing

Every interval:

1. Read a snapshot from GitHub: open pull requests and what the persistent
   previews point to. On any error, stop: a missing pull request would delete
   data.
2. Plan the targets: the persistent previews, then one per further branch with an
   open pull request.
3. Queue the removal of every stored preview without a target.
4. List new targets as pending and queue a task for each. With
   `on_new_pull_request: nothing`, the preview of a pull request begins with the
   stored action `stop` instead. It deploys the preview:
   read and render the Compose file, pull the images that depend on the preview,
   `up --wait`, connect to the edge network, read the revision label, record the
   result. A stopped preview is stopped again instead.

A refresh request does steps 1, 2 and 4 for the targets of one branch.

At start, before the first sync, Branchverse reconnects to the edge networks of
running previews, so that routes do not depend on GitHub. At most once an hour it
deletes old unused images.

## User actions

An action is first stored on the preview, in the column `requested`, and then
carried out by a task. It does not wait for a sync and, except for reading a new
Compose file, does not need GitHub.

| Action | Stored | The task |
| --- | --- | --- |
| Start | nothing | Deploys, which starts the containers. |
| Stop | `stop`, until started; also on a new preview that waits for a user | Runs `compose stop`; every sync repeats it. |
| Restart | `restart`, until one attempt | Deploys with `--force-recreate`. |
| Delete | `delete`, until removed | Removes containers, networks, volumes and the record. The next sync adds the preview anew. |

A later action replaces an earlier one, except that a deletion cannot be undone.

## Queue

Everything that changes containers runs in one queue:

- Tasks of one preview run one after another. At most eight tasks run at a time.
- A task that has not started is replaced by the next one of the same preview, so
  there is never more than one waiting per preview. A user action only adds a
  task if none is waiting, because a waiting one reads the stored action too.
- The repository is read by one caller at a time, and the result is queued before
  the next read. An older state can therefore not replace a newer one.

Every task is idempotent, so an interrupted one is repaired by the next sync. The
image cleanup does not wait for the queue: if it deletes an image that has just
been pulled, Docker pulls it again when starting.

## Storage

SQLite with the tables `previews` and `api_key`, both owned by the preview domain.
Writes are single statements, so no explicit transactions are needed.
`requested` is never overwritten by a state update, so an action chosen during a
deployment is kept.

## Networking

Each preview has its Compose networks plus its edge network. The deployment
example publishes port 8080 on the loopback address of the host, bound to the
network `branchverse_default` by `gw_priority`.

## Security

**Trust model.** Everyone who can push a branch to the repository is trusted.
Their code runs on the host. The checks below limit accidents and casual misuse;
they do not make containers a sandbox against a determined attacker.

| Measure | Purpose |
| --- | --- |
| Pull requests from forks are ignored. | Strangers cannot run anything. |
| Empty answers for [unknown hosts](#unknown-hosts). | Scanning host names does not reveal the service. |
| Compose allow-list; only the re-serialised model is executed. | No host mounts, privileges, devices or foreign volumes and networks. |
| Docker receives a minimal environment; interpolation is limited. | A Compose file cannot read secrets of the process, only the [shared variables](../user/configuration.md#shared-variables). |
| Interpolated values are checked like the rest of the file; shared values are hidden in messages. | A variable cannot bypass the allow-list, and messages do not reveal values by accident. |
| One edge network per preview. | Previews cannot reach each other. |
| In a container, only connections to loopback or to an address of a network that existed at start are accepted. Preview networks never count. | Previews cannot call Branchverse and bypass the access control, also on networks joined later. |
| Cross-origin protection on the API. | Pages on preview hosts cannot control previews or manage the API key. |
| Refresh needs an API key of 256 random bits; only its SHA-256 is stored, and wrong keys are limited. | The path may be exempt from access control. |
| Configuration file readable by its owner only. | Protects the GitHub token. |
| Scratch image, non-root user, read-only filesystem, no capabilities. | Small attack surface. |
| Bounded request bodies, concurrent log requests and deployments, timeouts. | Limited resource use. |

**Known weaknesses.**

- The **Docker socket** gives Branchverse root access to the host. This is the
  documented exception to a hardened deployment; use a dedicated host.
- **No login.** The proxy in front is the only protection. Anyone who reaches port
  8080 can use the overview page, including everything on the front network. A port
  published on another address than loopback may also be reachable for previews
  through the host.
- **Shared variables** are readable by every previewed branch, appear in
  container logs if an application prints them, and are stored in the rendered
  Compose files below `data_dir`.
- **Sessions of the access control**, in cookies for the whole domain or in
  headers, reach preview code, which could reuse them.
- Preview hosts share the registrable domain. An application can set cookies for
  the parent domain.
- Containers may run as root inside, and CPU, memory and disk use is unlimited
  unless the Compose file sets limits.
