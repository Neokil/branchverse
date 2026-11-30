# Product overview

## Purpose

Run several versions of one application at the same time, so that a change can be
tried in a browser before it is merged.

Users are the members of a small, trusted team with one application repository
and fewer than about ten open pull requests.

## Non-goals

- Building images. CI does that.
- TLS, authentication and user management. A reverse proxy in front provides
  them.
- Previews for pull requests from forks.
- Several repositories per installation (run one installation per repository,
  on separate hosts).
- Managing secrets, such as separate values per preview. Previews only share one
  file of variables.
- Production hosting, scaling or high availability.
- Sleeping idle previews, limiting their resources or scheduling across hosts.
- Backing up the data inside previews.

## Acceptance criteria

| # | Criterion | Verified by |
| --- | --- | --- |
| 1 | The configured persistent previews always exist, by default `latest` and `edge`; without a release or branch, the preview says so. | Go, browser, container |
| 2 | An open pull request gets a preview at `<name>.<domain>`, or `<name>-<domain>` if configured. It starts at once unless configured to wait for a user. | Go, browser, container |
| 3 | Each preview is its own Compose stack, defined by `deploy/compose.branchverse.yml` at its commit, with the configured image tagged for its branch. | Go, container |
| 4 | A preview whose image is not pushed yet waits and starts once it is. | Go, container |
| 5 | A new image or commit redeploys the preview and keeps its data. | Go, container |
| 6 | Closing the pull request removes containers, networks and volumes. | Go, container |
| 7 | Nothing is removed while GitHub cannot be read completely. | Go, browser |
| 8 | The overview lists every preview with link, status, last update and logs. | Frontend, browser |
| 9 | Deleting removes the data of exactly one preview, after confirmation, and the next sync creates it again from scratch if it is still wanted. | Go, frontend, browser, container |
| 10 | A Compose file that could reach the host is rejected. | Go tests |
| 11 | Previews cannot reach each other or Branchverse, or read its secrets other than the shared variables. | Go, container |
| 12 | State survives restarts and can be backed up and restored. | Go, container |
| 13 | A missing configuration file is created with default values. | Go, container |
| 14 | With the API key, a branch is deployed at once; without it, nothing happens. | Go, browser, container |
| 15 | The API key is generated, replaced and revoked on the overview page. | Go, frontend, browser |
| 16 | If an image names its commit, the overview shows whether it is current. | Go, browser, container |
| 17 | Old unused images are deleted. | Go, container |
| 18 | A stopped preview stays stopped, also across new commits, until it is started. | Go, browser, container |
| 19 | Start and restart deploy the newest image at once and keep the data; restart replaces the containers. | Go, frontend, browser, container |
| 20 | Hosts that are neither the overview nor a preview get an empty answer. | Go, browser, container |
| 21 | A Compose file can pass shared variables from the server to its services; messages do not show their values. | Go, container |

"Browser" means the Playwright tests, "container" the checks in
`tests/container`.
