# Branchverse

Self-hosted preview environments: Branchverse runs every pull request, plus
latest and edge, as its own Docker Compose stack on its own subdomain.

- `latest.example.com` runs the newest release, `edge.example.com` the default
  branch.
- `feature-login.example.com` appears when a pull request for `feature/login` is
  opened, follows new images, and is removed with its data when it is closed.
- `example.com` lists all previews with their status, logs and a data reset.

It polls GitHub, so the server needs no inbound connection. Your CI builds the
images; Branchverse runs them. Access control is left to Cloudflare Access.

## Quickstart

You need a Linux host with Docker, a domain on Cloudflare and CI that pushes an
image per branch.

1. Add a [`compose.preview.yml`](docs/user/compose-file.md) to your application
   repository and push images from [CI](docs/user/setup.md#2-push-images-from-ci).
2. Protect the domain with [Cloudflare Access](docs/user/setup.md#3-cloudflare).
3. Copy [`deploy/`](deploy/) to the host, fill in `.env` and the secrets, then:

   ```sh
   docker compose up -d
   ```

The [setup guide](docs/user/setup.md) describes every step. No release has been
published yet; until then, build the image with `make image` and set
`BRANCHVERSE_IMAGE=branchverse:dev`.

> **Security:** Branchverse controls the Docker daemon, which equals root access
> to the host, and runs the code of your pull requests. Use a dedicated host and
> only preview repositories whose contributors you trust. See
> [security](docs/technical/architecture.md#security).

## Documentation

| For | Document |
| --- | --- |
| Product scope | [Overview](docs/product/overview.md) |
| Installing | [Setup](docs/user/setup.md), [configuration](docs/user/configuration.md), [Compose file](docs/user/compose-file.md) |
| Running | [Operations](docs/user/operations.md) |
| Developing | [Architecture](docs/technical/architecture.md), [development](docs/technical/development.md), [releases](docs/technical/releases.md), [decisions](docs/technical/decisions.md) |
| Open points | [Questions](questions.md) |

## License

[MIT](LICENSE). Notices of bundled software: [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).
