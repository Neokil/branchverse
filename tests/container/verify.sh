#!/usr/bin/env bash
# Verifies the production image with a real Docker daemon, using the deployment
# example. Needs Linux, Docker 28 or newer with Compose, curl, jq and Node.js,
# and the free ports 5000, 18080 and 18081. It removes all Compose projects named
# bv-* and all unused images, so only run it on a disposable host.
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
busybox=busybox:1.38.0@sha256:a46257e06c82ad85242d0d38077d0a52d9896389ca60a1a59d3463db586e5fa4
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
# push_app <tag> <version> [revision label]
push_app() {
  local labels=()
  if [ -n "${3:-}" ]; then labels=(--label "org.opencontainers.image.revision=$3"); fi
  docker build -q --build-arg VERSION="$2" "${labels[@]}" -t "localhost:5000/app:$1" "$root/tests/container/app" >/dev/null
  docker push -q "localhost:5000/app:$1" >/dev/null
  # Only the registry may provide the image, as on a real server. Branchverse
  # may already run it, so the tag has to be removed by force.
  docker image rm --force "localhost:5000/app:$1" >/dev/null
}
resources() {
  docker "$1" ls -q --filter "label=com.docker.compose.project=bv-$2" | wc -l | tr -d ' '
}

healthy() { curl -fsS "$base/healthz"; }
# Reads the whole input, so that the writer is not interrupted.
contains() { grep -- "$1" >/dev/null; }
logged() { compose logs --no-color branchverse 2>&1 | contains "$1"; }
# write_config <poll interval> <image cleanup age>
write_config() {
  # The file may belong to Branchverse, but the directory allows replacing it.
  rm -f "$work/config/config.yaml"
  cat >"$work/config/config.yaml" <<EOF
repository: acme/app
image: localhost:5000/app
domain: $domain
public_scheme: http
persistent_branches: [latest, edge, staging, retired]
github_api_url: http://host.docker.internal:18081
github_token_file: github_token
shared_env_file: shared.env
poll_interval: $1
image_cleanup_after: $2
EOF
  chmod 644 "$work/config/config.yaml"
}
# reconfigure <poll interval> <image cleanup age>
reconfigure() {
  compose stop branchverse
  write_config "$@"
  compose start branchverse
  wait_for "the restarted server" healthy
}

step "image contents"
[ "$(docker image inspect -f '{{.Config.User}}' "$IMAGE")" = "65532:65532" ] || fail "image does not run as 65532"
docker run --rm --read-only --entrypoint /usr/local/bin/docker "$IMAGE" compose version
if docker run --rm --entrypoint /bin/sh "$IMAGE" -c true >/dev/null 2>&1; then fail "image contains a shell"; fi
mkdir "$work/fresh"
chmod 777 "$work/fresh"
if output=$(docker run --rm --read-only -v "$work/fresh:/config" "$IMAGE" 2>&1); then
  fail "started without a configuration"
fi
contains "created a configuration file" <<<"$output" || fail "unexpected output: $output"
[ -f "$work/fresh/config.yaml" ] || fail "no configuration file was created"

step "registry, fake GitHub and deployment"
docker run -d --name bv-test-registry -p 127.0.0.1:5000:5000 \
  registry:3.1.2@sha256:82f6ff4a7f982960c8aa51617fea3aabc485df6e55cce80d22deb1de36f1bc3c >/dev/null
wait_for "the registry" curl -fsS http://127.0.0.1:5000/v2/
push_app latest latest-1
push_app edge edge-1 0000000
push_app staging staging-1

jq -n --rawfile compose "$root/tests/container/compose.branchverse.yml" '{
  pulls: [{number: 1, title: "Say hello", branch: "feature/hello", sha: "aaa1111"}],
  release: {tag: "v1.0.0", sha: "bbb1111"},
  edge: "ccc1111",
  branches: {staging: "5555555"},
  compose: $compose
}' >"$work/state.json"
HOST=0.0.0.0 PORT=18081 STATE="$work/state.json" node "$root/tests/fakegithub/server.mjs" &
github_pid=$!
wait_for "the fake GitHub" curl -fsS "$fake/_state"

cp "$root/deploy/compose.yml" "$work/compose.yml"
mkdir -p "$work/config/docker"
printf '%s\n' "$token" >"$work/config/github_token"
echo '{}' >"$work/config/docker/config.json"
# Compose must not expand the dollar sign.
printf 'SHARED_SECRET=%s\n' 'shared-$HOME-value' >"$work/config/shared.env"
chmod 755 "$work" "$work/config/docker"
# Branchverse, which runs as another user, creates the configuration here.
chmod 777 "$work/config"
chmod 444 "$work/config/github_token" "$work/config/shared.env" "$work/config/docker/config.json"
cat >"$work/.env" <<EOF
BRANCHVERSE_IMAGE=$IMAGE
BRANCHVERSE_BIND=127.0.0.1:18080
DOCKER_GID=$(stat -c %g /var/run/docker.sock)
EOF

step "the first start creates the configuration"
compose up -d branchverse
wait_for "the configuration file" test -f "$work/config/config.yaml"
wait_for "the explanation" logged "invalid configuration in /config/config.yaml"
compose stop branchverse
docker run --rm -v "$work/config:/config:ro" "$busybox" cat /config/config.yaml |
  contains '^persistent_branches:' || fail "the new configuration is incomplete"

write_config 2s 0
compose up -d branchverse
wait_for "the configured server" healthy
container=$(compose ps -q branchverse)
[ "$(docker inspect -f '{{.HostConfig.ReadonlyRootfs}}' "$container")" = true ] || fail "root filesystem is writable"

step "overview page"
curl -fsS -H "Host: $domain" "$base/" | grep -q '<div id="root">' || fail "frontend is not embedded"
for host in "unknown.test" "unknown.$domain"; do
  answer=$(curl -s -o /dev/null -w '%{http_code} %{size_download}' -H "Host: $host" "$base/healthz")
  [ "$answer" = "404 0" ] || fail "$host answered $answer"
done

step "persistent previews start, the pull request waits for its image"
wait_for "latest" serves latest latest-1
wait_for "edge" serves edge edge-1
wait_for "staging" serves staging staging-1
wait_for "the missing branch" has_status retired waiting
wait_for "waiting state" has_status feature-hello waiting
[ "$(curl -s -o /dev/null -w '%{http_code}' -H "Host: feature-hello.$domain" "$base/")" = 503 ] || fail "expected 503"

step "the image is pushed"
push_app feature-hello feature-1 aaa1111
wait_for "the preview" serves feature-hello feature-1
wait_for "running state" has_status feature-hello running

step "image revisions"
[ "$(preview_field feature-hello imageRevision)" = aaa1111 ] || fail "no revision"
[ "$(preview_field feature-hello imageOutdated)" = false ] || fail "current image reported as outdated"
[ "$(preview_field edge imageOutdated)" = true ] || fail "old image not reported"
[ -z "$(preview_field latest imageRevision)" ] || fail "revision without a label"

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
gateway=$(docker exec "$web" ip route | awk '/^default/ {print $3; exit}')
[ -n "$gateway" ] || fail "the preview has no gateway"
if docker exec "$web" wget -q -T 3 -O- --header "Host: $domain" "http://$gateway:18080/" >/dev/null 2>&1; then
  fail "a preview reached Branchverse through the host"
fi
# A reverse proxy running next to Branchverse can still reach it.
docker run --rm --network branchverse_default "$busybox" \
  wget -q -T 3 -O- --header "Host: $domain" http://branchverse:8080/healthz >/dev/null ||
  fail "the front network cannot reach Branchverse"
if docker inspect -f '{{json .Config.Env}}' "$web" | grep -q "$token"; then fail "token leaked"; fi
docker inspect -f '{{json .Config.Env}}' "$web" | grep -q "PUBLIC_URL=http://feature-hello.$domain" || fail "URL not passed"
docker inspect -f '{{json .Config.Env}}' "$web" | grep -qF '"SHARED=shared-$HOME-value"' || fail "shared variable not passed"

step "a new image redeploys and keeps data"
docker exec "$web" sh -c 'echo keep-me > /www/data/marker.txt'
push_app feature-hello feature-2 aaa2222
change_repository '.pulls[0].sha = "aaa2222"'
wait_for "the new version" serves feature-hello feature-2
[ "$(page feature-hello /data/marker.txt)" = keep-me ] || fail "data was lost on redeploy"

step "unchanged images are only checked"
sleep 6
since=$(date -u +%Y-%m-%dT%H:%M:%SZ)
sleep 10
requests=$(docker logs --since "$since" bv-test-registry 2>&1 | grep '/v2/app/manifests/' || true)
contains '"HEAD ' <<<"$requests" || fail "the registry was not asked"
if grep '"GET ' <<<"$requests"; then fail "unchanged images were downloaded again"; fi

step "a branch is refreshed on request"
key=$(curl -fsS -X POST -H "Host: $domain" "$base/api/api-key" | jq -r .key)
# refresh <key> <branch> prints the status code.
refresh() {
  curl -s -o /dev/null -w '%{http_code}' -X POST -G -H "Host: $domain" -H "X-API-Key: $1" \
    --data-urlencode "branch=$2" "$base/api/hooks/refresh"
}
# With a long interval, only a request can deploy after the first check.
reconfigure 1h 0
sleep 20
push_app feature-hello feature-3 aaa3333
change_repository '.pulls[0].sha = "aaa3333"'
sleep 5
serves feature-hello feature-2 || fail "deployed without a request"
[ "$(refresh bv_wrong feature/hello)" = 401 ] || fail "a wrong key was accepted"
[ "$(refresh "$key" unknown)" = 404 ] || fail "an unknown branch was accepted"
[ "$(refresh "$key" feature/hello)" = 202 ] || fail "the refresh was refused"
wait_for "the refreshed version" serves feature-hello feature-3
[ "$(page feature-hello /data/marker.txt)" = keep-me ] || fail "data was lost on refresh"
reconfigure 2s 0

step "logs"
api /api/previews/feature-hello/logs | jq -r .logs | contains 'web-1' || fail "no logs"

# action <preview> <action> [header] prints the status code.
action() {
  curl -s -o /dev/null -w '%{http_code}' -X POST -H "Host: $domain" -H "${3:-X-Test: 1}" \
    "$base/api/previews/$1/$2"
}
running_containers() { docker ps -q --filter "label=com.docker.compose.project=bv-$1"; }

step "a stopped preview stays stopped"
docker exec "$web" sh -c 'echo keep-me > /www/data/marker.txt'
[ "$(action feature-hello stop)" = 202 ] || fail "the stop was refused"
wait_for "the stop" has_status feature-hello stopped
[ -z "$(running_containers feature-hello)" ] || fail "containers are still running"
[ "$(curl -s -o /dev/null -w '%{http_code}' -H "Host: feature-hello.$domain" "$base/")" = 503 ] || fail "expected 503"
sleep 6 # several checks
has_status feature-hello stopped || fail "a check changed the status"
[ -z "$(running_containers feature-hello)" ] || fail "a check started the preview"
# A preview without containers can be stopped too.
[ "$(action retired stop)" = 202 ] || fail "the stop was refused"
wait_for "the stop of a preview that never started" has_status retired stopped
[ "$(action retired start)" = 202 ] || fail "the start was refused"
wait_for "waiting again" has_status retired waiting

step "start and restart pull the newest image without waiting for a check"
reconfigure 1h 0
sleep 20
[ -z "$(running_containers feature-hello)" ] || fail "restarting Branchverse started the preview"
push_app feature-hello feature-4 aaa4444
[ "$(action feature-hello start)" = 202 ] || fail "the start was refused"
wait_for "the started version" serves feature-hello feature-4
[ "$(page feature-hello /data/marker.txt)" = keep-me ] || fail "data was lost while stopped"
wait_for "running state" has_status feature-hello running
old_container=$(docker inspect -f '{{.Id}}' "$web")
push_app feature-hello feature-5 aaa5555
[ "$(action feature-hello restart)" = 202 ] || fail "the restart was refused"
wait_for "the restarted version" serves feature-hello feature-5
wait_for "the end of the restart" has_status feature-hello running
[ "$(docker inspect -f '{{.Id}}' "$web")" != "$old_container" ] || fail "the container was not replaced"
old_container=$(docker inspect -f '{{.Id}}' "$web")
[ "$(action feature-hello restart)" = 202 ] || fail "the restart was refused"
replaced() {
  [ "$(docker inspect -f '{{.Id}}' "$web")" != "$old_container" ] && serves feature-hello feature-5
}
wait_for "a restart without a new image" replaced
[ "$(page feature-hello /data/marker.txt)" = keep-me ] || fail "data was lost on restart"
wait_for "running state" has_status feature-hello running

step "delete removes a preview, and the next check creates it from scratch"
[ "$(action feature-hello delete 'Sec-Fetch-Site: same-site')" = 403 ] || fail "a cross-origin deletion was accepted"
page feature-hello /data/marker.txt >/dev/null || fail "data was removed by a rejected request"
[ "$(action feature-hello delete)" = 202 ] || fail "the deletion was refused"
deleted() {
  [ -z "$(preview_field feature-hello status)" ] &&
    [ "$(docker ps -aq --filter label=com.docker.compose.project=bv-feature-hello | wc -l)" -eq 0 ] &&
    [ "$(resources volume feature-hello)" -eq 0 ] &&
    [ "$(resources network feature-hello)" -eq 0 ]
}
wait_for "the deletion" deleted
reconfigure 2s 0 # checks at once
wait_for "the new preview" serves feature-hello feature-5
if page feature-hello /data/marker.txt >/dev/null 2>&1; then fail "the data survived the deletion"; fi

step "restart and recreation keep state and routes"
docker exec "$web" sh -c 'echo survives > /www/data/marker.txt'
compose restart branchverse
wait_for "routing after restart" serves feature-hello feature-5
compose up -d --force-recreate branchverse
wait_for "routing after recreation" serves feature-hello feature-5
[ "$(page feature-hello /data/marker.txt)" = survives ] || fail "data was lost"

step "backup and restore of the data directory"
before=$(preview_field feature-hello deployedAt)
compose stop branchverse
mkdir "$work/backup"
docker run --rm -v branchverse_data:/data:ro -v "$work/backup:/backup" "$busybox" \
  tar -C /data -czf /backup/data.tar.gz .
docker run --rm -v branchverse_data:/data "$busybox" find /data -mindepth 1 -delete
docker run --rm -v branchverse_data:/data -v "$work/backup:/backup:ro" "$busybox" \
  tar -C /data -xzf /backup/data.tar.gz
compose start branchverse
wait_for "the restored server" serves feature-hello feature-5
[ "$(preview_field feature-hello deployedAt)" = "$before" ] || fail "restored data differs"
[ "$(refresh "$key" feature/hello)" = 202 ] || fail "the API key was not restored"

step "a closed pull request removes everything"
change_repository '.pulls = []'
wait_for "removal" deleted
serves edge edge-1 || fail "edge was affected"

step "a pull request that never started can be closed"
change_repository '.pulls = [{number: 2, title: "No image", branch: "never-built", sha: "ddd1111"}]'
wait_for "waiting state" has_status never-built waiting
change_repository '.pulls = []'
gone() { [ -z "$(preview_field never-built status)" ]; }
wait_for "removal of the waiting preview" gone

step "old unused images are deleted"
printf 'FROM %s\nLABEL branchverse.test=unused\n' "$busybox" | docker build -q -t bv-test-unused - >/dev/null
sleep 2
reconfigure 2s 1s
unused_gone() { ! docker image inspect bv-test-unused; }
wait_for "removal of the unused image" unused_gone
docker image inspect "$IMAGE" >/dev/null || fail "an image in use was deleted"
serves edge edge-1 || fail "edge was affected"

step "routes return while GitHub is down"
change_repository '.failing = true'
compose up -d --force-recreate branchverse
wait_for "routing without GitHub" serves edge edge-1
change_repository '.failing = false'

step "graceful shutdown"
container=$(compose ps -q branchverse)
started=$(date +%s)
compose stop branchverse
[ $(($(date +%s) - started)) -lt 20 ] || fail "shutdown was too slow"
[ "$(docker inspect -f '{{.State.ExitCode}}' "$container")" = 0 ] || fail "exit code is not 0"

step "all container checks passed"
