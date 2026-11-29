# Configuration

Branchverse reads one YAML file:

- `config.yaml` in the directory of the binary, or
- the file given with `--config <path>`.

The image uses `--config /config/config.yaml`; the deployment example maps
`/config` to the directory `config` on the host.

If the file does not exist, Branchverse creates it with the default values and
comments, readable by its own user only. The start then fails until the required
settings are filled in.

Changes take effect after a restart. Invalid values stop the start with a list of
all problems, and unknown keys are rejected. Missing keys keep their default.
Relative paths start at the directory of the file.

## Settings

| Key | Default | Meaning |
| --- | --- | --- |
| `repository` | required | Previewed repository, `owner/name`. **Changing it removes all previews and their data.** |
| `image` | required | Application image without a tag, such as `neokil/my-app` or `registry.example.com/team/app`. The tag is derived from the branch. |
| `domain` | required | Host of the overview page, without scheme or port. Previews use `<name>.<domain>`. |
| `public_scheme` | `https` | Scheme of the public addresses: `https` or `http`. |
| `persistent_branches` | `[latest, edge]` | Previews that always exist, see below. |
| `edge_branch` | default branch | Branch behind `edge`. |
| `compose_file` | `deploy/compose.branchverse.yml` | Path of the Compose file in the repository. |
| `github_token` | none | GitHub token. Without a token, only public repositories work, at 60 requests per hour, which is too few for the default interval. |
| `github_token_file` | none | File containing the token, instead of `github_token`. |
| `github_api_url` | `https://api.github.com` | For GitHub Enterprise: `https://host/api/v3`. |
| `poll_interval` | `60s` | How often GitHub and the registry are checked; at least `1s`. |
| `deploy_timeout` | `10m` | Limit for deploying, stopping or removing one preview. Starting the containers is limited to 5 minutes. |
| `image_cleanup_after` | `24h` | Unused images are deleted once they are this old, see [cleaning up](operations.md#cleaning-up). `0` keeps them. |
| `listen_address` | `:8080` | Address of the HTTP server. In a container, connections arriving on [preview networks](../technical/architecture.md#security) are refused whatever it is. |
| `data_dir` | `/data` | Database and rendered Compose files. Must persist. |
| `container` | detected | Name of the container Branchverse runs in, which it connects to preview networks. The detection uses the host name, so set this if you set a custom `hostname`. `none` if it does not run in a container. |
| `docker_bin` | `docker` | Docker CLI to use. |

The Docker CLI also honours the environment variables `DOCKER_HOST` and
`DOCKER_CONFIG`. In the image, `DOCKER_CONFIG` is `/config/docker`.

## Persistent previews

```yaml
persistent_branches:
  - latest      # the newest GitHub release
  - edge        # the default branch, or edge_branch
  - develop     # any other entry is a branch name
```

- `latest` and `edge` use the image tags of the same name. Other branches use the
  tag derived from their name.
- A listed branch that does not exist is shown as waiting.
- A pull request from a listed branch is shown on its preview.
- An empty list (`[]`) leaves only the previews of pull requests.
- **Removing an entry removes its preview and data**, unless a pull request still
  needs that branch.

## Variables of the deployment example

[`deploy/.env.example`](../../deploy/.env.example) configures Docker Compose, not
Branchverse:

| Variable | Meaning |
| --- | --- |
| `DOCKER_GID` | Group that owns the Docker socket. |
| `BRANCHVERSE_BIND` | Address and port published for the reverse proxy; default `127.0.0.1:8080`. |
| `BRANCHVERSE_IMAGE` | Image of Branchverse; default `neokil/branchverse:latest`. |

## GitHub rate limit

One check needs about five requests, one more for each persistent branch and one
per new commit, so the default interval stays far below the limit of 5000
requests per hour. Each [refresh request](operations.md#refresh-from-ci) reads
the repository once more.
