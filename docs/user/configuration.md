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
| `domain` | required | Host of the overview page, without scheme or port. |
| `preview_separator` | `.` | Joins preview name and domain, see [preview host names](#preview-host-names). `.` or `-`. |
| `public_scheme` | `https` | Scheme of the public addresses: `https` or `http`. |
| `persistent_branches` | `[latest, edge]` | Previews that always exist, see below. |
| `on_new_pull_request` | `autostart` | What happens to the preview of a [new pull request](#new-pull-requests): `autostart` or `nothing`. |
| `edge_branch` | default branch | Branch behind `edge`. |
| `compose_file` | `deploy/compose.branchverse.yml` | Path of the Compose file in the repository. |
| `shared_env_file` | none | File with [shared variables](#shared-variables) for the Compose files, such as secrets. |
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

## Shared variables

Values that must not be in the repository, such as API keys, can be defined on
the server. Every [preview Compose file](compose-file.md#variables) can use them
as `${NAME}`.

```yaml
shared_env_file: shared.env
```

```sh
# shared.env
API_KEY=key-for-previews-only
SMTP_PASSWORD=pa$word, taken as written
```

With the deployment example, the file is `config/shared.env`. It must be
readable by Branchverse and should be readable by nobody else:

```sh
sudoedit config/shared.env
sudo chown 65532 config/shared.env
sudo chmod 400 config/shared.env
docker compose restart branchverse
```

Format:

- One `NAME=value` per line. A name consists of letters, digits and `_`, and does
  not start with a digit.
- Everything after the first `=` is the value, including spaces and quotes.
  Nothing is expanded, and a value cannot span several lines.
- Empty lines and lines starting with `#` are ignored. A `#` within a value
  belongs to it.
- Names starting with `BRANCHVERSE_` are reserved.
- An invalid line, a name defined twice or a missing file stops the start. The
  message names the line number, not its content.

All previews, including `latest` and `edge`, receive the same values. A service
gets only those that its Compose file passes on. After changing the file,
restart Branchverse; the next check updates the containers of running previews
that use a changed value. Stopped previews receive it when they are started. A
preview whose file uses a removed name fails, and its containers keep running
with the old value.

**Use credentials meant for previews only.**

- **Whoever can push a branch that is previewed can read every value**, because
  the Compose file and the code of that branch can receive it.
- Messages on the overview page and about failed previews in the log of
  Branchverse show `***` instead of a value. Values of fewer than four
  characters are not hidden.
- **Container logs are shown as they are**: what an application prints appears on
  the overview page.
- The values are stored in the rendered Compose files below `data_dir`, and so in
  its [backups](operations.md#backup-and-restore), and `docker inspect` shows
  them.

## Preview host names

With `domain: preview.example.com`, the preview `login` is served at:

| `preview_separator` | Host name | DNS and certificate cover |
| --- | --- | --- |
| `"."` | `login.preview.example.com` | `*.preview.example.com` |
| `"-"` | `login-preview.example.com` | `*.example.com` |

- Use `-` if you cannot get a certificate for names two levels below your
  domain. Cloudflare's free
  [Universal SSL](https://developers.cloudflare.com/ssl/edge-certificates/universal-ssl/limitations/),
  for example, covers `*.example.com` only.
- Write `"-"` with quotes; without them, the file cannot be read.
- With `-`, the domain needs at least three parts, and its first part at most 49
  characters. That part shares the first label of a host name with the preview
  name, so long [names](compose-file.md#preview-names) are shortened earlier.
- **Changing the setting changes the address of every preview.** At the next
  check, stacks whose Compose file uses `BRANCHVERSE_HOST` or `BRANCHVERSE_URL`
  are updated. A preview whose name becomes shorter or longer is removed **with
  its data** and created anew.

## New pull requests

| `on_new_pull_request` | A new preview of a pull request |
| --- | --- |
| `autostart` | is started at once. |
| `nothing` | is listed as stopped. It runs once someone presses **Start** on the overview page. |

`nothing` suits repositories with many open pull requests. It only decides how a
preview begins:

- A started preview is updated automatically, like any other.
- A [refresh request](operations.md#refresh-from-ci) does not start it.
- Persistent previews are always started, also if they have a pull request.
- Changing the setting does not start or stop previews that already exist.
- A deleted preview, or one whose pull request was reopened after it was removed,
  is new again.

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
