# Setup

## Requirements

| What | Details |
| --- | --- |
| Host | Linux (amd64 or arm64), used for previews only. Docker Engine 28 or newer with Compose 2.33.1 or newer. |
| DNS | Records pointing to your reverse proxy for the domain, such as `preview.example.com`, and for a wildcard covering the [preview host names](configuration.md#preview-host-names): `*.preview.example.com`, or `*.example.com` with `preview_separator: "-"`. |
| Reverse proxy | Any proxy or tunnel that meets the [requirements below](#3-reverse-proxy). It is not part of Branchverse. |
| Certificate | For HTTPS, one that covers the domain and the preview host names. A wildcard covers one level only: `*.example.com` does not cover `app.preview.example.com`. |
| Access control | Provided by your proxy or network. **Branchverse has no login.** |
| Repository | On GitHub, with CI that pushes an image for every branch to a container registry. |
| Outbound access | HTTPS to GitHub and to your registry. GitHub does not need to reach the server. |

## 1. Add a Compose file

Add `deploy/compose.branchverse.yml` to your application repository. Start from
the [example](../../deploy/compose.branchverse.example.yml) and read the
[reference](compose-file.md). Merge it into the default branch, so that new
branches contain it.

`latest` reads the file from the tag of the newest release. Releases made before
you added the file show "does not contain deploy/compose.branchverse.yml".

## 2. Push images from CI

Branchverse expects these tags of the configured `image`:

| Preview | Image tag |
| --- | --- |
| `latest` | `latest` |
| `edge` | `edge` |
| a branch (pull request or persistent) | the branch name, with characters other than `A-Z a-z 0-9 _ . -` replaced by `-` |

This workflow for the application repository produces them on Docker Hub. It uses
the variable `DOCKERHUB_IMAGENAME` and the secrets `DOCKERHUB_USERNAME` and
`DOCKERHUB_TOKEN` of that repository; set `image` in Branchverse to the same name.
Other registries work the same way.

```yaml
name: Preview images
on:
  push:
    branches: ["**"]
  release:
    types: [published]

jobs:
  image:
    runs-on: ubuntu-latest
    permissions:
      contents: read
    steps:
      - uses: actions/checkout@v7
      - uses: docker/login-action@v4
        with:
          username: ${{ secrets.DOCKERHUB_USERNAME }}
          password: ${{ secrets.DOCKERHUB_TOKEN }}
      - id: meta
        uses: docker/metadata-action@v6
        with:
          images: ${{ vars.DOCKERHUB_IMAGENAME }}
          flavor: latest=false
          tags: |
            type=ref,event=branch
            type=raw,value=edge,enable={{is_default_branch}}
            type=raw,value=latest,enable=${{ github.event_name == 'release' && !github.event.release.prerelease }}
      - uses: docker/build-push-action@v7
        with:
          context: .
          push: true
          tags: ${{ steps.meta.outputs.tags }}
          labels: ${{ steps.meta.outputs.labels }}
      # Optional: deploy at once instead of waiting for the next check.
      - name: Refresh the preview
        env:
          BRANCHVERSE_API_KEY: ${{ secrets.BRANCHVERSE_API_KEY }}
          BRANCH: ${{ github.event_name == 'release' && 'latest' || github.ref_name }}
        run: |
          status=$(curl -sS -o /dev/null -w '%{http_code}' -X POST -G \
            -H "X-API-Key: $BRANCHVERSE_API_KEY" --data-urlencode "branch=$BRANCH" \
            https://preview.example.com/api/hooks/refresh)
          # 404: the branch has no preview, because it has no pull request.
          case $status in 202 | 404) ;; *) echo "Refresh failed: $status" >&2; exit 1 ;; esac
```

Pin the actions to commit SHAs according to your own policy. Do not name a
branch `latest` or `edge`: its image would overwrite the special tag. For the last
step, see [refresh from CI](operations.md#refresh-from-ci).

The label `org.opencontainers.image.revision` is optional. If it holds the commit
the image was built from, as in this workflow, the overview shows whether a
preview runs the latest commit. Workflows triggered by `pull_request` events
would label a merge commit; set the label to
`${{ github.event.pull_request.head.sha }}` there.

Branchverse checks the registry every interval. Docker Hub does not count
[version checks](https://docs.docker.com/docker-hub/usage/pulls/) towards its
pull limits, only downloads.

## 3. Reverse proxy

Branchverse speaks plain HTTP. The proxy in front of it has to:

1. Accept the domain and the preview host names, and terminate TLS.
2. Forward them to Branchverse and **keep the `Host` header**, which selects the
   preview.
3. **Restrict access** to the domain and all preview host names to the people who
   may use them. Whoever reaches the overview can read logs, stop and delete
   previews and create API keys.
4. Forward WebSocket upgrades, if your application uses them.

If CI should [refresh previews](operations.md#refresh-from-ci), let the path
prefix `/api/hooks/` **on the domain itself** pass without access control; those
requests need an API key. Do not exempt anything else.

The deployment example publishes Branchverse on `127.0.0.1:8080` for a proxy on
the same host. A proxy in a container can instead join the network
`branchverse_default` and use `http://branchverse:8080`. Do not publish the port
on an address that others, including previews, can reach.

Requests reach previews with all their cookies and headers, including those of
your access control, so the code of a preview can read them.

Set up access control **before** the DNS records lead to the server.

### One level below your domain

With `preview_separator: "-"`, the preview host names are siblings of your other
hosts:

- A wildcard record `*.example.com` sends every name without a record of its own
  to the proxy. For names that are neither the domain nor a preview, Branchverse
  answers an [empty "404"](../technical/architecture.md#unknown-hosts).
- Access control has to cover `*-preview.example.com` in addition to
  `preview.example.com`. A rule for `*.preview.example.com` does not match.
- With Cloudflare, create a proxied `*` record, route `*.example.com` to
  Branchverse in the tunnel, and add the Access
  [application domains](https://developers.cloudflare.com/cloudflare-one/policies/access/app-paths/)
  `preview.example.com` and `*-preview.example.com`. Check in a private browser
  window that a preview asks for a login.

## 4. GitHub token

Create a fine-grained personal access token limited to the application
repository, with read access to **Contents** and **Pull requests**.

## 5. Install

Copy the [`deploy/`](../../deploy/) directory to the host and run inside it:

```sh
cp .env.example .env
stat -c %g /var/run/docker.sock      # value for DOCKER_GID in .env
mkdir -p config/docker
sudo chown -R 65532 config           # Branchverse runs as this user
docker compose up -d
```

The first start creates `config/config.yaml` and stops, because required settings
are missing; Docker keeps restarting it. Fill in at least `repository`, `image`,
`domain` and `github_token` (see [configuration](configuration.md)):

```sh
sudoedit config/config.yaml
docker compose restart branchverse
docker compose logs -f branchverse
curl -fsS http://127.0.0.1:8080/healthz
```

Open `https://preview.example.com` through your proxy.

If your previews need secrets, add
[shared variables](configuration.md#shared-variables).

### Private images

Put registry credentials into `config/docker/config.json`. For Docker Hub, use an
access token with read access:

```sh
auth=$(printf '%s:%s' YOUR_USER YOUR_TOKEN | base64 -w0)
printf '{"auths":{"https://index.docker.io/v1/":{"auth":"%s"}}}' "$auth" |
  sudo tee config/docker/config.json >/dev/null
sudo chown 65532 config/docker/config.json
sudo chmod 400 config/docker/config.json
```

For another registry, replace the address with its host name. Credential helpers
configured on the host do not work inside the container.

## Docker networks

Every preview uses at least two Docker networks. With its default address pools,
Docker can create only about 30 networks. For more than a handful of previews,
add smaller pools to `/etc/docker/daemon.json` and restart Docker:

```json
{ "default-address-pools": [{ "base": "172.20.0.0/14", "size": 24 }] }
```

Choose a range that does not collide with your own networks.
