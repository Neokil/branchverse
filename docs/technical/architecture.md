# Architecture

```text
browser ── Cloudflare Access ── Tunnel ── Branchverse ──┬── overview page, API
                                            │           └── <name>.<domain> ── preview web service
                                            ├── polls ── GitHub API
                                            └── Docker socket ── one Compose project per preview
```

One Go binary serves the frontend and API, routes subdomains and keeps the stacks
up to date.

## Packages

| Package | Responsibility |
| --- | --- |
| `cmd/branchverse` | Wiring, commands, shutdown. |
| `internal/preview` | Domain: which previews should exist, deployment, removal, reset. |
| `internal/preview/storage` | SQLite repository, migrations, backup. |
| `internal/preview/httpapi` | The API in [`api/openapi.yaml`](../../api/openapi.yaml). |
| `internal/stack` | Validation and rendering of Compose files. |
| `internal/github` | Reads pull requests, releases and files. |
| `internal/docker` | Runs the Docker CLI and Compose. |
| `internal/gateway` | Chooses overview or preview by host name; reverse proxy. |
| `internal/config` | Environment variables. |
| `internal/webui` | Embeds and serves the built frontend. |
| `web` | React overview page. |

## Reconciliation

Every interval, and right after a reset request:

1. Read a snapshot from GitHub. On any error, stop: a missing pull request would
   delete data.
2. Plan the targets: `latest`, `edge`, one per branch with an open pull request.
3. Remove stored previews without a target.
4. For each target: read and render the Compose file, pull the images that use
   the tag, `up --wait`, connect to the edge network, record the result.

At start, before the first read, Branchverse reconnects to the edge networks of
running previews, so that routes do not depend on GitHub.

Runs never overlap. Up to four previews are processed in parallel. Every step is
idempotent, so an interrupted run is repaired by the next one.

## Storage

SQLite in one table owned by the preview domain. Writes are single statements, so
no explicit transactions are needed. `reset_requested` is never overwritten by a
state update, so a request made during a deployment is kept.

## Networking

Each preview has its Compose networks plus `bv-<name>-edge`, which only its web
service and Branchverse join. The web service gets the alias `bv-<name>` there.
No ports are published.

In the deployment example, Branchverse listens only on its address in the front
network (alias `branchverse-front`), which it shares with the tunnel. A preview
therefore cannot call Branchverse, neither for the API nor to reach another
preview through the proxy.

## Security

**Trust model.** Everyone who can push a branch to the repository is trusted.
Their code runs on the host. The checks below limit accidents and casual misuse;
they do not make containers a sandbox against a determined attacker.

| Measure | Purpose |
| --- | --- |
| Pull requests from forks are ignored. | Strangers cannot run anything. |
| Compose allow-list; only the re-serialised model is executed. | No host mounts, privileges, devices or foreign volumes and networks. |
| Docker receives a minimal environment; interpolation is limited. | The GitHub token cannot be read by a Compose file. |
| One edge network per preview. | Previews cannot reach each other. |
| Listening on the front network only. | Previews cannot bypass Cloudflare Access. |
| Cross-origin protection on the API. | Pages on preview subdomains cannot trigger a reset. |
| The Cloudflare Access cookie and token header are removed from proxied requests. | Preview code cannot replay the visitor's session. |
| Scratch image, non-root user, read-only filesystem, no capabilities. | Small attack surface. |
| Bounded request bodies and concurrent log requests, timeouts. | Limited resource use. |

**Known weaknesses.**

- The **Docker socket** gives Branchverse root access to the host. This is the
  documented exception to a hardened deployment; use a dedicated host.
- **No own authentication.** Cloudflare Access is the only protection. Anyone who
  reaches port 8080 directly can use the overview page, including everything on
  the front network. The default listen address `:8080`, used outside the
  deployment example, also accepts requests from previews.
- Preview subdomains share the registrable domain. An application can set
  cookies for the parent domain.
- Containers may run as root inside, and CPU, memory and disk use is unlimited
  unless the Compose file sets limits.
