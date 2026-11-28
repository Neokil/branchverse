#!/usr/bin/env bash
# Verifies the production image with a real Docker daemon, using the deployment
# example. Needs Linux, Docker with Compose, curl, jq and Node.js, and the free
# ports 5000, 18080 and 18081. It removes all Compose projects named bv-*, so
# do not run it on a host with real previews.
#
#   IMAGE=branchverse:dev tests/container/verify.sh
set -euo pipefail

IMAGE=${IMAGE:?set IMAGE to the image to verify}
root=$(cd "$(dirname "$0")/../.." && pwd)
work=$(mktemp -d)
domain=preview.test
base=http://127.0.0.1:18080
fake=http://127.0.0.1:18081
token=container-test-token
github_pid=

step() { printf '\n=== %s\n' "$*"; }
fail() {
  printf 'FAILED: %s\n' "$*" >&2
  exit 1
}

compose() {
  docker compose --project-directory "$work" -f "$work/compose.yml" -f "$root/tests/container/compose.override.yml" "$@"
}

remove_previews() {
  local ids
  ids=$(docker ps -aq --filter name='^bv-' --filter label=com.docker.compose.project)
  # shellcheck disable=SC2086 # the lists are split on purpose
  if [ -n "$ids" ]; then docker rm -f $ids >/dev/null; fi
  ids=$(docker volume ls -q --filter name='^bv-')
  # shellcheck disable=SC2086
  if [ -n "$ids" ]; then docker volume rm -f $ids >/dev/null; fi
  ids=$(docker network ls -q --filter name='^bv-')
  # shellcheck disable=SC2086
  if [ -n "$ids" ]; then docker network rm $ids >/dev/null; fi
}

cleanup() {
  status=$?
  if [ "$status" -ne 0 ]; then
    step "diagnostics"
    compose logs --no-color --tail 200 branchverse || true
    docker ps -a || true
    curl -s -H "Host: $domain" "$base/api/previews" | jq . || true
  fi
  compose down --volumes --remove-orphans >/dev/null 2>&1 || true
  remove_previews || true
  docker rm -f bv-test-registry >/dev/null 2>&1 || true
  if [ -n "$github_pid" ]; then kill "$github_pid" 2>/dev/null || true; fi
  rm -rf "$work"
  exit "$status"
}
trap cleanup EXIT

# wait_for <description> <command...>: retries for up to two minutes.
wait_for() {
  local what=$1
  shift
  for _ in $(seq 1 120); do
    if "$@" >/dev/null 2>&1; then return 0; fi
    sleep 1
  done
  fail "timed out waiting for $what"
}

api() { curl -fsS -H "Host: $domain" "$base$1"; }
preview_field() { api /api/previews | jq -r --arg n "$1" ".previews[] | select(.name == \$n) | .$2"; }
has_status() { [ "$(preview_field "$1" status)" = "$2" ]; }
page() { curl -fsS -H "Host: $1.$domain" "$base$2"; }
serves() { [ "$(page "$1" /version.txt)" = "$2" ]; }
set_repository() { curl -fsS -X PUT --data-binary @"$work/state.json" "$fake/_state" >/dev/null; }
change_repository() {
  jq "$1" "$work/state.json" >"$work/state.next"
  mv "$work/state.next" "$work/state.json"
  set_repository
}
push_app() {
  docker build -q --build-arg VERSION="$2" -t "localhost:5000/app:$1" "$root/tests/container/app" >/dev/null
  docker push -q "localhost:5000/app:$1" >/dev/null
  # Only the registry may provide the image, as on a real server. Branchverse
  # may already run it, so the tag has to be removed by force.
  docker image rm --force "localhost:5000/app:$1" >/dev/null
}
resources() {
  docker "$1" ls -q --filter "label=com.docker.compose.project=bv-$2" | wc -l | tr -d ' '
}

step "image contents"
[ "$(docker image inspect -f '{{.Config.User}}' "$IMAGE")" = "65532:65532" ] || fail "image does not run as 65532"
docker run --rm "$IMAGE" version
docker run --rm --read-only --entrypoint /usr/local/bin/docker "$IMAGE" compose version
if docker run --rm --entrypoint /bin/sh "$IMAGE" -c true >/dev/null 2>&1; then fail "image contains a shell"; fi

step "registry, fake GitHub and deployment"
docker run -d --name bv-test-registry -p 127.0.0.1:5000:5000 \
  registry:3.0.0@sha256:6c5666b861f3505b116bb9aa9b25175e71210414bd010d92035ff64018f9457e >/dev/null
wait_for "the registry" curl -fsS http://127.0.0.1:5000/v2/
push_app latest latest-1
push_app edge edge-1

jq -n --rawfile compose "$root/tests/container/compose.preview.yml" '{
  pulls: [{number: 1, title: "Say hello", branch: "feature/hello", sha: "aaa1111"}],
  release: {tag: "v1.0.0", sha: "bbb1111"},
  edge: "ccc1111",
  compose: $compose
}' >"$work/state.json"
HOST=0.0.0.0 PORT=18081 STATE="$work/state.json" node "$root/tests/fakegithub/server.mjs" &
github_pid=$!
wait_for "the fake GitHub" curl -fsS "$fake/_state"

cp "$root/deploy/compose.yml" "$work/compose.yml"
mkdir -p "$work/secrets" "$work/docker-config"
printf '%s\n' "$token" >"$work/secrets/github_token"
echo '{}' >"$work/docker-config/config.json"
chmod 755 "$work" "$work/secrets" "$work/docker-config"
chmod 444 "$work/secrets/github_token" "$work/docker-config/config.json"
cat >"$work/.env" <<EOF
BRANCHVERSE_IMAGE=$IMAGE
BRANCHVERSE_REPOSITORY=acme/app
BRANCHVERSE_DOMAIN=$domain
BRANCHVERSE_POLL_INTERVAL=2s
DOCKER_GID=$(stat -c %g /var/run/docker.sock)
TUNNEL_TOKEN=unused-in-this-test
EOF
compose up -d --wait --wait-timeout 60 branchverse
container=$(compose ps -q branchverse)
[ "$(docker inspect -f '{{.HostConfig.ReadonlyRootfs}}' "$container")" = true ] || fail "root filesystem is writable"
[ "$(docker inspect -f '{{.State.Health.Status}}' "$container")" = healthy ] || fail "not healthy"

step "overview page"
curl -fsS -H "Host: $domain" "$base/" | grep -q '<div id="root">' || fail "frontend is not embedded"

step "latest and edge start, the pull request waits for its image"
wait_for "latest" serves latest latest-1
wait_for "edge" serves edge edge-1
wait_for "waiting state" has_status feature-hello waiting
[ "$(curl -s -o /dev/null -w '%{http_code}' -H "Host: feature-hello.$domain" "$base/")" = 503 ] || fail "expected 503"

step "the image is pushed"
push_app feature-hello feature-1
wait_for "the preview" serves feature-hello feature-1
wait_for "running state" has_status feature-hello running

step "previews are isolated and receive no secrets"
web=bv-feature-hello-web-1
if docker exec "$web" wget -q -T 3 -O- http://bv-edge:8080/version.txt >/dev/null 2>&1; then
  fail "a preview can reach another preview"
fi
# The control request shows that the probe itself works.
docker exec "$web" wget -q -T 3 -O- --header "Host: $domain" http://127.0.0.1:8080/version.txt >/dev/null ||
  fail "the probe does not work"
for network in bv-feature-hello-edge branchverse_default; do
  address=$(docker inspect -f "{{(index .NetworkSettings.Networks \"$network\").IPAddress}}" "$container")
  [ -n "$address" ] || fail "Branchverse is not on $network"
  for host in "$domain" "edge.$domain"; do
    if docker exec "$web" wget -q -T 3 -O- --header "Host: $host" "http://$address:8080/" >/dev/null 2>&1; then
      fail "a preview reached Branchverse as $host over $network"
    fi
  done
done
if docker inspect -f '{{json .Config.Env}}' "$web" | grep -q "$token"; then fail "token leaked"; fi
docker inspect -f '{{json .Config.Env}}' "$web" | grep -q "PUBLIC_URL=http://feature-hello.$domain" || fail "URL not passed"

step "a new image redeploys and keeps data"
docker exec "$web" sh -c 'echo keep-me > /www/data/marker.txt'
push_app feature-hello feature-2
change_repository '.pulls[0].sha = "aaa2222"'
wait_for "the new version" serves feature-hello feature-2
[ "$(page feature-hello /data/marker.txt)" = keep-me ] || fail "data was lost on redeploy"

step "logs"
api /api/previews/feature-hello/logs | jq -r .logs | grep -q 'web-1' || fail "no logs"

step "reset"
status=$(curl -s -o /dev/null -w '%{http_code}' -X POST -H "Host: $domain" -H 'Sec-Fetch-Site: same-site' \
  "$base/api/previews/feature-hello/reset")
[ "$status" = 403 ] || fail "cross-origin reset returned $status"
page feature-hello /data/marker.txt >/dev/null || fail "data was removed by a rejected request"
curl -fsS -X POST -H "Host: $domain" "$base/api/previews/feature-hello/reset"
marker_gone() { [ "$(preview_field feature-hello resetPending)" = false ] && serves feature-hello feature-2 && ! page feature-hello /data/marker.txt; }
wait_for "the reset" marker_gone

step "restart and recreation keep state and routes"
docker exec "$web" sh -c 'echo survives > /www/data/marker.txt'
compose restart branchverse
wait_for "routing after restart" serves feature-hello feature-2
compose up -d --force-recreate --wait --wait-timeout 60 branchverse
wait_for "routing after recreation" serves feature-hello feature-2
[ "$(page feature-hello /data/marker.txt)" = survives ] || fail "data was lost"

step "backup and restore"
before=$(preview_field feature-hello deployedAt)
compose exec -T branchverse /usr/local/bin/branchverse backup /data/backup.db
compose stop branchverse
docker run --rm -v branchverse_data:/data \
  busybox:1.37.0@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec \
  sh -c 'rm -f /data/branchverse.db /data/branchverse.db-wal /data/branchverse.db-shm &&
    mv /data/backup.db /data/branchverse.db && chown 65532:65532 /data/branchverse.db'
compose start branchverse
wait_for "the restored server" serves feature-hello feature-2
[ "$(preview_field feature-hello deployedAt)" = "$before" ] || fail "restored data differs"

step "a closed pull request removes everything"
change_repository '.pulls = []'
removed() {
  [ -z "$(preview_field feature-hello status)" ] &&
    [ "$(docker ps -aq --filter label=com.docker.compose.project=bv-feature-hello | wc -l)" -eq 0 ] &&
    [ "$(resources volume feature-hello)" -eq 0 ] &&
    [ "$(resources network feature-hello)" -eq 0 ]
}
wait_for "removal" removed
serves edge edge-1 || fail "edge was affected"

step "a pull request that never started can be closed"
change_repository '.pulls = [{number: 2, title: "No image", branch: "never-built", sha: "ddd1111"}]'
wait_for "waiting state" has_status never-built waiting
change_repository '.pulls = []'
gone() { [ -z "$(preview_field never-built status)" ]; }
wait_for "removal of the waiting preview" gone

step "routes return while GitHub is down"
change_repository '.failing = true'
compose up -d --force-recreate --wait --wait-timeout 60 branchverse
wait_for "routing without GitHub" serves edge edge-1
change_repository '.failing = false'

step "graceful shutdown"
container=$(compose ps -q branchverse)
started=$(date +%s)
compose stop branchverse
[ $(($(date +%s) - started)) -lt 20 ] || fail "shutdown was too slow"
[ "$(docker inspect -f '{{.State.ExitCode}}' "$container")" = 0 ] || fail "exit code is not 0"

step "all container checks passed"
