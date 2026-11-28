# Setup

## Requirements

- A Linux host (amd64 or arm64) used for previews only, with Docker Engine and
  the Compose plugin.
- A domain managed by Cloudflare.
- A GitHub repository whose CI pushes container images.

## 1. Add a Compose file

Add `compose.preview.yml` to the root of your application repository. Start from
[`deploy/compose.preview.example.yml`](../../deploy/compose.preview.example.yml)
and read the [reference](compose-file.md). Merge it into the default branch, so
that new branches contain it.

`latest` reads the file from the tag of the newest release. Releases made before
you added the file show "does not contain compose.preview.yml".

## 2. Push images from CI

Branchverse expects these tags:

| Preview | Image tag |
| --- | --- |
| `latest` | `latest` |
| `edge` | `edge` |
| pull request | the branch name, with characters other than `A-Z a-z 0-9 _ . -` replaced by `-` |

This workflow for the application repository produces them:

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
      packages: write
    steps:
      - uses: actions/checkout@v7
      - uses: docker/login-action@v4
        with:
          registry: ghcr.io
          username: ${{ github.actor }}
          password: ${{ secrets.GITHUB_TOKEN }}
      - id: meta
        uses: docker/metadata-action@v6
        with:
          images: ghcr.io/${{ github.repository }}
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
```

Pin the actions to commit SHAs according to your own policy. Do not name a
branch `latest` or `edge`: its image would overwrite the special tag.

## 3. Cloudflare

Set up access control **before** the hostnames reach your server. Use a domain
that is only used for previews, because the wildcard catches every subdomain.

1. In Zero Trust, create an **Access application** of the type self-hosted that
   covers both `example.com` and `*.example.com`, with a policy that allows only
   your team. Both hostnames are required: one without protection exposes either
   the overview page (including logs and reset) or all previews.
2. Create a **Tunnel** and copy its token.
3. Add two public hostnames to the tunnel, `example.com` and `*.example.com`,
   both with the service `http://branchverse:8080`.
4. Check the DNS records: both names need a proxied `CNAME` to
   `<tunnel-id>.cfargotunnel.com`. Cloudflare may not create the wildcard record
   for you.

Cloudflare's free certificate covers `example.com` and one level below it. A
deeper domain such as `*.preview.example.com` needs an additional certificate
product.

## 4. GitHub token

Create a fine-grained personal access token limited to the application
repository, with read access to **Contents** and **Pull requests**.

## 5. Install

Copy the [`deploy/`](../../deploy/) directory to the host and run inside it:

```sh
cp .env.example .env
stat -c %g /var/run/docker.sock      # value for DOCKER_GID
mkdir -p secrets docker-config
printf '%s' 'github_pat_...' > secrets/github_token
echo '{}' > docker-config/config.json
```

For private images, put registry credentials into `docker-config/config.json`.
For GHCR, use a token with `read:packages`:

```sh
auth=$(printf '%s:%s' YOUR_USER YOUR_TOKEN | base64 -w0)
printf '{"auths":{"ghcr.io":{"auth":"%s"}}}' "$auth" > docker-config/config.json
```

Credential helpers configured on the host do not work inside the container.

Branchverse runs as user 65532, which has to read both files:

```sh
sudo chown 65532 secrets/github_token docker-config/config.json
sudo chmod 400 secrets/github_token docker-config/config.json
```

Edit `.env` (see [configuration](configuration.md)), then start:

```sh
docker compose up -d
docker compose ps                      # branchverse should become healthy
docker compose logs -f branchverse
```

Open `https://example.com`.

## Docker networks

Every preview uses at least two Docker networks. With its default address pools,
Docker can create only about 30 networks. For more than a handful of previews,
add smaller pools to `/etc/docker/daemon.json` and restart Docker:

```json
{ "default-address-pools": [{ "base": "172.20.0.0/14", "size": 24 }] }
```

Choose a range that does not collide with your own networks.
