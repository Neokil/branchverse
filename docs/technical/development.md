# Development

## Tools

- Go as declared in `go.mod`
- Node.js as declared in `.nvmrc`
- GNU Make
- Docker, only for `make image` and `make container-test`

sqlc, golangci-lint, govulncheck and actionlint are run through `go run` at the
versions pinned in the [`Makefile`](../../Makefile). The first run compiles them
and takes several minutes.

## Commands

| Command | Does |
| --- | --- |
| `make check` | Format check, lint, type check, generation check, tests, build, audits. |
| `make format` | Formats Go and frontend files. |
| `make generate` | Runs sqlc, the API type generator and the notices script. |
| `make test` / `make test-race` | Go and frontend tests; the race detector needs a C compiler. |
| `make e2e` | Builds, installs Chromium and runs Playwright. |
| `make build` | Frontend and binary in `bin/`. |
| `make image` | Production image. |
| `make container-test` | Verifies the image; Linux only, see the script header. |

On Linux, `make e2e` may need the browser's system libraries once:
`npm --prefix web exec -- playwright install-deps chromium`.

## Run locally

Browsers resolve `*.localhost` to your machine:

```sh
make build
BRANCHVERSE_REPOSITORY=owner/name BRANCHVERSE_DOMAIN=localhost \
BRANCHVERSE_PUBLIC_SCHEME=http BRANCHVERSE_DATA_DIR=./data \
BRANCHVERSE_LISTEN_ADDR=127.0.0.1:8080 BRANCHVERSE_GITHUB_TOKEN=... \
./bin/branchverse
```

Outside a container, Branchverse starts stacks but cannot route to them, because
it is not on their networks. For frontend work, run `npm --prefix web run dev`
next to the server; it proxies the API.

To work without Docker or GitHub, use the fakes of the browser tests:
`tests/fakegithub/server.mjs` and `tests/fakedocker`.

## Tests

| Level | Location |
| --- | --- |
| Business rules, adapters, database | `*_test.go` next to the code; storage tests use real SQLite. |
| API contract | `internal/preview/httpapi` validates responses against the OpenAPI file. |
| Components | `web/src/**/*.test.tsx` |
| Browser journeys, accessibility, layout | `web/e2e` |
| Production image with real Docker | `tests/container/verify.sh` |
