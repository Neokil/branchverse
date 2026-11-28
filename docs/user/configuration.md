# Configuration

Branchverse is configured through environment variables. Invalid values stop the
start with a list of all problems.

| Variable | Default | Meaning |
| --- | --- | --- |
| `BRANCHVERSE_REPOSITORY` | required | Previewed repository, `owner/name`. **Changing it removes all previews and their data.** |
| `BRANCHVERSE_DOMAIN` | required | Host of the overview page, without scheme or port. Previews use `<name>.<domain>`. |
| `BRANCHVERSE_GITHUB_TOKEN_FILE` | none | File containing the GitHub token. |
| `BRANCHVERSE_GITHUB_TOKEN` | none | The token itself; prefer the file. Without a token, only public repositories work, at 60 requests per hour, which is too few for the default interval. |
| `BRANCHVERSE_GITHUB_API_URL` | `https://api.github.com` | For GitHub Enterprise: `https://host/api/v3`. |
| `BRANCHVERSE_EDGE_BRANCH` | default branch | Branch behind `edge`. |
| `BRANCHVERSE_COMPOSE_FILE` | `compose.preview.yml` | Path of the Compose file in the repository. |
| `BRANCHVERSE_POLL_INTERVAL` | `60s` | How often GitHub and the registry are checked; at least `1s`. |
| `BRANCHVERSE_DEPLOY_TIMEOUT` | `10m` | Limit for deploying or removing one preview. Starting the containers is limited to 5 minutes. |
| `BRANCHVERSE_PUBLIC_SCHEME` | `https` | Scheme of the public URLs. |
| `BRANCHVERSE_LISTEN_ADDR` | `:8080` | Address of the HTTP server. The deployment example uses `branchverse-front:8080`, which keeps previews out; see [security](../technical/architecture.md#security). |
| `BRANCHVERSE_DATA_DIR` | `/data` | Database and rendered Compose files. Must persist. |
| `BRANCHVERSE_CONTAINER` | detected | Name of the container Branchverse runs in, which it connects to preview networks. The detection uses the host name, so set this if you set a custom `hostname`. `none` disables connecting. |
| `BRANCHVERSE_DOCKER_BIN` | `docker` | Docker CLI to use. |

The Docker CLI also honours `DOCKER_HOST` and `DOCKER_CONFIG`. In the image,
`DOCKER_CONFIG` is `/config/docker`.

## Variables of the deployment example

[`deploy/.env.example`](../../deploy/.env.example) additionally has:

| Variable | Meaning |
| --- | --- |
| `BRANCHVERSE_IMAGE` | Image to run; defaults to the latest published release. |
| `DOCKER_GID` | Group that owns the Docker socket. |
| `TUNNEL_TOKEN` | Token of the Cloudflare Tunnel. |

The deployment example passes only the variables listed in its
`environment` block. Add others there.

## GitHub rate limit

One check needs about four requests plus one per new commit, so the default
interval stays far below the limit of 5000 requests per hour.
