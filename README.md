# Branchverse

Self-hosted preview environments: Branchverse runs every pull request as its own
Docker Compose stack on its own subdomain, next to the branches that should always
be available.

- `latest.example.com` runs the newest release, `edge.example.com` the default
  branch. Which previews always exist is configurable.
- `feature-login.example.com` appears when a pull request for `feature/login` is
  opened, follows new images, and is removed with its data when it is closed.
- `example.com` lists all previews with their status, logs and a data reset.

It polls GitHub, so GitHub needs no access to the server. CI can also ask for a
branch to be deployed at once, with an API key. Your CI builds the images;
Branchverse runs them.

## Quickstart

You need:

- a Linux host with Docker 28 or newer,
- a domain with a wildcard record (`example.com` and `*.example.com`),
- a reverse proxy that terminates TLS, keeps the `Host` header and controls
  access, and
- CI that pushes an image per branch.

1. Add a [`compose.preview.yml`](docs/user/compose-file.md) to your application
   repository and push images from [CI](docs/user/setup.md#2-push-images-from-ci).
2. Point your [reverse proxy](docs/user/setup.md#3-reverse-proxy) at port 8080.
3. Copy [`deploy/`](deploy/) to the host, set `DOCKER_GID` in `.env`, then:

   ```sh
   mkdir -p config/docker && sudo chown -R 65532 config
   docker compose up -d        # creates config/config.yaml
   sudoedit config/config.yaml # repository, image, domain, github_token
   docker compose restart branchverse
   ```

The [setup guide](docs/user/setup.md) describes every step. No release has been
published yet; until then, build the image with `make image` and set
`BRANCHVERSE_IMAGE=branchverse:dev`.

> **Security:** Branchverse has no login. It controls the Docker daemon, which
> equals root access to the host, and runs the code of your pull requests. Protect
> it with your proxy, use a dedicated host and only preview repositories whose
> contributors you trust. See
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
