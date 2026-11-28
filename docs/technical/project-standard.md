# Project standard

Baseline for the project. Deliver working features through UI, API, database, tests and production container. Keep the design proportionate; document justified exceptions.

## Stack and structure

- **Backend:** Go, sqlc, Goose, SQL database chosen for deployment needs.
- **Frontend:** React, strict TypeScript, Vite, Vitest, Playwright.
- **Delivery:** Docker, GitHub Actions, MIT license.
- Frontend and backend sources stay separate; they ship as one static Go binary serving frontend and API.

```text
cmd/<app>/                    # Entrypoint and dependency composition
internal/<domain>/            # Business rules, services, HTTP adapters
  storage/                    # Repository adapters and generated sqlc code
    queries/                  # Domain-owned SQL
    migrations/               # Goose migrations
web/
  src/features/               # Feature components, hooks, tests
  src/components/             # Shared UI components
  src/api/                    # Typed API client
  e2e/                        # Playwright tests and fixtures
api/openapi.yaml              # HTTP contract
.github/workflows/            # CI and release workflows
scripts/                      # Generation and maintenance tools
tests/container/              # Production runtime verification
deploy/                       # Hardened Compose example
docs/                         # Product, user and developer documentation
CLAUDE.md                     # Agent rules and check commands
README.md                     # Purpose, quickstart, doc links
THIRD_PARTY_NOTICES.md        # Required dependency and asset notices
Makefile                      # Stable development commands (make check)
Dockerfile                    # Multi-stage build ending in scratch
```

## Architecture and API

- Domain-driven: organize backend by business capability with small interfaces between domains.
- Business rules are independent of HTTP, SQL and generated types. Handlers translate requests, services enforce rules, storage runs queries.
- Each top-level domain owns its schema, queries and migrations. Never access another domain's tables; use interfaces.
- Define transaction boundaries. Use timeouts, bounded background work and graceful shutdown.
- Frontend is organized by feature; API access is centralized in `src/api`.
- Keep OpenAPI in sync with the implementation (auth, schemas, errors, pagination). Generate frontend types from it and validate it in CI.

## Data and security

- Parameterized sqlc queries only. Commit SQL, generated code and append-only migrations together; CI checks generated code is fresh.
- Never edit applied migrations. Test fresh install and upgrade with existing data.
- Enforce authorization and input validation in the backend; bound request sizes and auth attempts.
- HTTPS in production, appropriate cookie/CSRF/CORS controls.
- Secrets are loaded at runtime and never in source, images, bundles or logs. Document config with safe example values.
- Automate dependency updates and vulnerability checks.

## Production container

- Multi-stage Dockerfile ending in `FROM scratch`, static binary (`CGO_ENABLED=0`), fixed numeric non-root UID/GID, exec-form entrypoint.
- Deployment example: read-only root filesystem, explicit writable mounts, dropped capabilities, `no-new-privileges`.
- Pin base-image digests, keep a minimal `.dockerignore`, no build secrets in layers.
- Health checks must not require a shell. Verify startup, health, persistence and shutdown on the real production image.

## Tests and workflow

- Go unit tests for business rules, frontend unit/component tests, real-database integration tests, API contract tests, Playwright E2E for critical journeys and failures.
- Deterministic, isolated fixtures; no production accounts or external side effects.
- CI runs formatting, lint, type checks, generation checks, audits and tests (Go race detector where supported).
- Pin tool versions, commit lockfiles. A clean clone must build and pass `make check`.
- Frontend covers loading, empty, error and recovery states, keyboard access, visible focus, labels and responsive layout.

## Documentation

- Markdown under `docs/` is the source of truth. Update docs together with code.
- Document purpose, non-goals, acceptance criteria, architecture, setup, configuration, operations and releases. Record consequential decisions briefly.
- Keep `CLAUDE.md` concise: architecture boundaries, generated-file rules, verification commands.

## CI and releases

- Workflows: `ci.yml` (coordination), `quality.yml` (lint, types, tests, generation, audits), `browsers.yml` (Playwright), `container.yml` (image checks), `release.yml` (verify, publish artifacts).
- Pin third-party Actions to full commit SHAs. Minimal token permissions, explicit timeouts, appropriate concurrency.
- Publish on a published GitHub release after checks pass: multi-arch image with SBOM and provenance. Stable releases advance `latest`, prereleases do not. Never replace a version with different contents.

## Definition of done

- A feature works through all layers with meaningful tests passing.
- A clean clone runs, builds and passes the documented checks.
- The scratch image runs correctly; migration and restore paths are tested.
- Docs and licence notices are updated. The handoff lists executed checks, known limitations and required external settings. Report only verification actually performed.
