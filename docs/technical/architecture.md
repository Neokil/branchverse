# Architecture

```text
browser ── reverse proxy ── Branchverse ──┬── overview page, API
CI ─────── refresh ───────┘       │       └── <name>.<domain> ── preview web service
                                  ├── polls ── GitHub API
                                  └── Docker socket ── one Compose project per preview
```

One Go binary serves the frontend and API, routes subdomains and keeps the stacks
up to date. The reverse proxy, which provides TLS and access control, is not part
of it.

## Packages

| Package | Responsibility |
| --- | --- |
| `cmd/branchverse` | The `--config` argument, wiring, shutdown. |
| `internal/preview` | Domain: which previews should exist, deployment, refresh, removal, reset, image cleanup, API key. |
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
4. A request for `<name>.<domain>` arrives. Branchverse takes the first label of
   the `Host` header, looks up the preview and forwards the request to
   `http://bv-<name>:8080`, which Docker resolves on the edge network.

The request keeps its `Host` header and receives `X-Forwarded-*` headers.
WebSocket upgrades are forwarded. An unknown name answers 404, a preview that has
not started 503.

## Reconciliation

Every interval, and right after a reset request:

1. Read a snapshot from GitHub: open pull requests and what the persistent
   previews point to. On any error, stop: a missing pull request would delete
   data.
2. Plan the targets: the persistent previews, then one per further branch with an
   open pull request.
3. Remove stored previews without a target.
4. For each target: read and render the Compose file, pull the images that depend
   on the preview, `up --wait`, connect to the edge network, read the revision
   label, record the result.
5. At most once an hour, delete old unused images.

At start, before the first read, Branchverse reconnects to the edge networks of
running previews, so that routes do not depend on GitHub.

Rounds never overlap. Up to four previews are processed in parallel. Every step is
idempotent, so an interrupted run is repaired by the next one.

## Refresh requests

A refresh reads a snapshot, selects the targets of the branch and queues them for
four workers of their own, which run step 4 above. At most 64 previews wait, and
a preview waits only once.

Rounds and workers share two rules:

- One lock per preview lets only one operation at a time work on a stack.
- Snapshots are numbered. An operation based on an older snapshot than the one
  already applied to a preview is skipped, so a long round cannot undo a refresh.

The image cleanup excludes all deployments, so no image disappears between being
pulled and being started.

## Storage

SQLite with the tables `previews` and `api_key`, both owned by the preview domain.
Writes are single statements, so no explicit transactions are needed.
`reset_requested` is never overwritten by a state update, so a request made during
a deployment is kept.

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
| Compose allow-list; only the re-serialised model is executed. | No host mounts, privileges, devices or foreign volumes and networks. |
| Docker receives a minimal environment; interpolation is limited. | A Compose file cannot read secrets of the process. |
| One edge network per preview. | Previews cannot reach each other. |
| In a container, only connections to loopback or to an address of a network that existed at start are accepted. Preview networks never count. | Previews cannot call Branchverse and bypass the access control, also on networks joined later. |
| Cross-origin protection on the API. | Pages on preview subdomains cannot reset data or manage the API key. |
| Refresh needs an API key of 256 random bits; only its SHA-256 is stored, and wrong keys are limited. | The path may be exempt from access control. |
| `Cf-Access-Jwt-Assertion` and the `CF_Authorization` cookie, which carry Cloudflare Access sessions, are removed from requests to previews. | Preview code cannot replay such a session. |
| Configuration file readable by its owner only. | Protects the GitHub token. |
| Scratch image, non-root user, read-only filesystem, no capabilities. | Small attack surface. |
| Bounded request bodies, concurrent log requests and waiting refreshes, timeouts. | Limited resource use. |

**Known weaknesses.**

- The **Docker socket** gives Branchverse root access to the host. This is the
  documented exception to a hardened deployment; use a dedicated host.
- **No login.** The proxy in front is the only protection. Anyone who reaches port
  8080 can use the overview page, including everything on the front network. A port
  published on another address than loopback may also be reachable for previews
  through the host.
- **Sessions of other access proxies**, in cookies for the whole domain or in the
  `Authorization` header, reach preview code unless the proxy removes them.
- Preview subdomains share the registrable domain. An application can set
  cookies for the parent domain.
- Containers may run as root inside, and CPU, memory and disk use is unlimited
  unless the Compose file sets limits.
