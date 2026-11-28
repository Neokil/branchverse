# Development commands. Run "make check" before every commit.
SQLC        := go run github.com/sqlc-dev/sqlc/cmd/sqlc@v1.31.1
GOLANGCI    := go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.15.0
GOVULNCHECK := go run golang.org/x/vuln/cmd/govulncheck@v1.10.0
ACTIONLINT  := go run github.com/rhysd/actionlint/cmd/actionlint@v1.7.12
NPM         := npm --prefix web

IMAGE   ?= branchverse:dev
VERSION ?= dev

ifeq ($(OS),Windows_NT)
EXE := .exe
endif

# Binaries are static. The race detector is the only target that needs cgo.
export CGO_ENABLED := 0

.PHONY: check deps format format-check lint typecheck generate generate-check \
	audit test test-race build web server e2e e2e-browser image container-test run

check: deps format-check lint typecheck generate-check test build audit

deps: web/node_modules/.package-lock.json

web/node_modules/.package-lock.json: web/package.json web/package-lock.json
	$(NPM) ci --no-audit --no-fund

format: deps
	$(GOLANGCI) fmt
	$(NPM) run format

format-check: deps
	$(GOLANGCI) fmt --diff
	$(NPM) run format:check

lint: deps
	$(GOLANGCI) run
	$(NPM) run lint
	$(NPM) run lint:openapi
	$(ACTIONLINT)

typecheck: deps
	go vet ./...
	$(NPM) run typecheck

generate: deps
	$(SQLC) generate
	$(NPM) run generate
	node scripts/notices.mjs

generate-check: generate
	node scripts/check-generated.mjs

audit: deps
	$(GOVULNCHECK) ./...
	$(NPM) audit --audit-level=high

test: deps
	go test ./...
	$(NPM) run test

test-race: export CGO_ENABLED := 1
test-race: deps
	go test -race ./...
	$(NPM) run test

build: web server

web: deps
	$(NPM) run build

server:
	go build -trimpath -ldflags "-X main.version=$(VERSION)" -o bin/branchverse$(EXE) ./cmd/branchverse

e2e-browser: deps
	$(NPM) exec -- playwright install chromium

e2e: build e2e-browser
	go build -o bin/fakedocker$(EXE) ./tests/fakedocker
	$(NPM) run e2e

image:
	docker build --build-arg VERSION=$(VERSION) -t $(IMAGE) .

# Needs Linux; see the header of the script.
container-test: image
	IMAGE=$(IMAGE) bash tests/container/verify.sh

run: build
	./bin/branchverse$(EXE) serve
