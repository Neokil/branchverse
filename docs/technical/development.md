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
| `make run` | Builds and starts with `bin/config.yaml`. |
| `make image` | Production image. |
| `make container-test` | Verifies the image; Linux only, see the script header. |

On Linux, `make e2e` may need the browser's system libraries once:
`npm --prefix web exec -- playwright install-deps chromium`.

## Run locally

Browsers resolve `*.localhost` to your machine. Create a configuration file in the
repository root, which git ignores:

```sh
make build
./bin/branchverse --config config.yaml   # creates the file and stops
```

Set at least:

```yaml
repository: owner/name
image: owner/image
domain: localhost
public_scheme: http
listen_address: "127.0.0.1:8080"
data_dir: data
github_token: github_pat_...
```

and run the same command again. Outside a container, Branchverse starts stacks but
cannot route to them, because it is not on their networks. For frontend work, run
`npm --prefix web run dev` next to the server; it proxies the API.

To work without Docker or GitHub, use the fakes of the browser tests: run
`tests/fakegithub/server.mjs`, set `github_api_url` to it and `docker_bin` to a
build of `tests/fakedocker`.

## Tests

| Level | Location |
| --- | --- |
| Business rules, adapters, database | `*_test.go` next to the code; storage tests use real SQLite. |
| API contract | `internal/preview/httpapi` validates responses against the OpenAPI file. |
| Components | `web/src/**/*.test.tsx` |
| Browser journeys, accessibility, layout | `web/e2e` |
| Production image with real Docker | `tests/container/verify.sh` |
