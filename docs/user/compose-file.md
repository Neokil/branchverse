# The preview Compose file

`deploy/compose.branchverse.yml` describes the stack of one preview. Branchverse
reads it at the commit being previewed. A complete
[example](../../deploy/compose.branchverse.example.yml) is tested with the code.
Another path can be set as `compose_file` in the
[configuration](configuration.md).

## Rules

1. **Exactly one service** has the label `branchverse.port` with the container
   port that serves HTTP. Requests to the preview's host name go there.
2. **At least one service** has `image: ${BRANCHVERSE_APP_IMAGE}`: the `image`
   from Branchverse's [configuration](configuration.md) with the tag of the
   preview.
3. Do not publish ports. Branchverse reaches the web service through a private
   network, see
   [how requests reach a preview](../technical/architecture.md#how-requests-reach-a-preview).

Further images that are built per branch, such as a worker, can use
`${BRANCHVERSE_TAG}`:

```yaml
services:
  web:
    image: ${BRANCHVERSE_APP_IMAGE}
    labels:
      branchverse.port: 8080
  worker:
    image: neokil/my-app-worker:${BRANCHVERSE_TAG}
  cache:
    image: redis:8-alpine
```

Images that use either variable are checked for updates on every sync and when a
preview is started or restarted.

## Variables

| Variable | Example for branch `feature/login` |
| --- | --- |
| `BRANCHVERSE_APP_IMAGE` | `neokil/my-app:feature-login` |
| `BRANCHVERSE_TAG` | `feature-login` |
| `BRANCHVERSE_NAME` | `feature-login` |
| `BRANCHVERSE_HOST` | `feature-login.example.com` |
| `BRANCHVERSE_URL` | `https://feature-login.example.com` |

Besides these, the file can use the
[shared variables](configuration.md#shared-variables) that the operator of
Branchverse defines on the server, for example for secrets. A service receives
such a value only where the file passes it on:

```yaml
services:
  web:
    image: ${BRANCHVERSE_APP_IMAGE}
    labels:
      branchverse.port: 8080
    environment:
      API_KEY: ${API_KEY}
```

To give several services the same values, use a YAML anchor:

```yaml
x-secrets: &secrets
  API_KEY: ${API_KEY}
  SMTP_PASSWORD: ${SMTP_PASSWORD}

services:
  web:
    image: ${BRANCHVERSE_APP_IMAGE}
    labels:
      branchverse.port: 8080
    environment: *secrets
  worker:
    image: neokil/my-app-worker:${BRANCHVERSE_TAG}
    environment:
      <<: *secrets
      QUEUE: mail
```

No other variable can be used, and forms such as `${NAME:-default}` are
rejected. Write a literal dollar sign as `$$`. Environment entries need a value
(`NAME=value`).

## Allowed keys

Compose files come from branches, so only keys that cannot affect the host or
other previews are accepted. Everything else is rejected with a message on the
overview page.

- Top level: `name` (ignored), `version` (ignored), `services`, `volumes`,
  `networks`, `x-*`.
- Services: `cap_drop`, `command`, `cpus`, `depends_on`, `entrypoint`,
  `environment`, `expose`, `healthcheck`, `hostname`, `image`, `init`, `labels`,
  `mem_limit`, `networks`, `platform`, `read_only`, `restart`, `security_opt`
  (only `no-new-privileges`), `shm_size`, `stop_grace_period`, `stop_signal`,
  `tmpfs`, `ulimits`, `user`, `volumes`, `working_dir`.
- Volumes: named volumes declared at the top level, anonymous volumes and
  `tmpfs`. No host paths. Declarations may set `driver: local` and `labels`.
- Networks: declarations may set `driver: bridge`, `internal` and `labels`.

Service names and `hostname` values consist of letters, digits, `_` and `-`;
names starting with `branchverse` or `bv-` are reserved. YAML anchors and merge
keys work. The file may
be 256 KiB at most.

Because only this one file is read from the repository, `build`, `env_file`,
`extends`, `include`, `configs` and `secrets` are not available.

## Behaviour

- A stack counts as started when all services are running, and healthy where a
  health check is defined (`docker compose up --wait`).
- Give long-running services `restart: unless-stopped`.
- A service that runs once and exits, such as a migration job, should be
  referenced with `depends_on` and `condition: service_completed_successfully`.
- Data lives in volumes. It survives new commits, images, stops and restarts, and
  is deleted when the preview is removed: by **Delete** or, for example, because
  its pull request was closed. Your application has to migrate its own schema.
- Resource limits are not enforced by Branchverse; set `mem_limit` and `cpus`.

## Preview names

The name starts the preview's
[host name](configuration.md#preview-host-names). It equals the image tag when
that is a lower-case DNS label that fits. Otherwise a short hash of the branch is
added: branch `Release_1.0` uses the image tag `Release_1.0` and a name like
`release-1-0-1a2b3c`. A name that is too long is shortened in the same way. If two
branches produce the same image tag, the preview of the newer pull request reports
a conflict.
