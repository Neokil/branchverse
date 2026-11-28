# Agent rules

Follow [docs/technical/project-standard.md](docs/technical/project-standard.md).
Do not guess: write open questions into `questions.md` in the repository root,
and delete the file once all are answered and recorded in the docs.

## Boundaries

- `internal/preview` holds the business rules. It depends on the `Source`,
  `Engine` and `Repository` interfaces and on `internal/stack`, never on HTTP,
  SQL or Docker details.
- `internal/preview/storage` is the only code that knows the database.
- `internal/stack` is the security boundary for Compose files: it allows listed
  keys only. Every new key needs a test showing why it cannot reach the host.
- `internal/docker` must not pass the process environment to Docker.
- The frontend calls the API through `web/src/api` only.
- Paths below `/api/hooks/` may be reachable without access control. Every
  handler there must check the API key; nothing else belongs below that prefix.
- Everything that changes containers (`internal/preview/deploy.go`) only runs as
  a task of the preview queue, which runs one at a time per preview. User actions
  are stored on the preview, and the task reads them there.
- `internal/config/default.yaml` is the only definition of default settings.

## Generated files

Never edit by hand; change the source and run `make generate`:

| File | Source |
| --- | --- |
| `internal/preview/storage/db/` | `storage/queries`, `storage/migrations` |
| `web/src/api/schema.ts` | `api/openapi.yaml` |
| `THIRD_PARTY_NOTICES.md` | `scripts/notices.mjs` and the dependencies |

Migrations are append-only. Never edit one that has been released.

## Verification

```sh
make check           # format, lint, types, generation, tests, build, audits
make test-race       # needs cgo
make e2e             # Playwright against the real server with fakes
make container-test  # Linux with Docker
```

Update `api/openapi.yaml` and `docs/` together with the code.
