#!/usr/bin/env bash
# Future GitHub-hosted CI only. No host configuration or production resources.
set -euo pipefail
if [[ "${GITHUB_ACTIONS:-}" != true || "${RUNNER_ENVIRONMENT:-}" != github-hosted || "${RUNNER_OS:-}" != Linux || "${RUNNER_ARCH:-}" != X64 ]]; then
  echo 'Runtime harness requires GitHub-hosted Linux AMD64.' >&2
  exit 1
fi
test "$PWD" = "$GITHUB_WORKSPACE"
test "${CYPRESS_BASE_URL:-}" = http://localhost:9000
test "${CYPRESS_MAILHOG_URL:-}" = http://localhost:8025
test "${CYPRESS_SMTP_HOST:-}" = mailhog
test "${CYPRESS_SMTP_PORT:-}" = 1025
test "$CYPRESS_SYSTEM_PASSWORD" = "$LIBREDESK_SYSTEM_USER_PASSWORD"
test -x ./libredesk

identity="pixeldesk-ci-${GITHUB_RUN_ID}-${GITHUB_RUN_ATTEMPT}"
network="${identity}-net"
runtime="$(mktemp -d "$RUNNER_TEMP/pixeldesk-runtime.XXXXXX")"
created=()
network_created=false
cleanup() {
  for container in "${created[@]}"; do
    if [[ "$(docker inspect -f '{{index .Config.Labels "pixeldesk.ci"}}' "$container" 2>/dev/null || true)" == "$identity" ]]; then
      docker rm -f "$container" > /dev/null 2>&1 || true
    fi
  done
  if [[ "$network_created" == true ]]; then docker network rm "$network" > /dev/null 2>&1 || true; fi
  rm -rf -- "$runtime"
}
trap cleanup EXIT INT TERM

# Pull before isolation; application and service containers never get an egress network.
runtime_image="$(awk '$1 == "FROM" { print $2; exit }' Dockerfile)"
[[ "$runtime_image" =~ ^alpine:[0-9]+\.[0-9]+\.[0-9]+$ ]]
for image in pgvector/pgvector:0.8.7-pg17-bookworm redis:7-alpine mailhog/mailhog:v1.0.1 "$runtime_image"; do
  docker pull "$image"
done
docker network create --internal --label pixeldesk.ci="$identity" "$network" > /dev/null
network_created=true
test "$(docker network inspect -f '{{.Internal}}' "$network")" = true

created+=("${identity}-db")
docker run -d --name "${identity}-db" --network "$network" --network-alias db --label pixeldesk.ci="$identity" \
  -e POSTGRES_USER=libredesk -e POSTGRES_PASSWORD=synthetic-ci-only -e POSTGRES_DB=libredesk \
  pgvector/pgvector:0.8.7-pg17-bookworm > /dev/null
created+=("${identity}-redis")
docker run -d --name "${identity}-redis" --network "$network" --network-alias redis --label pixeldesk.ci="$identity" redis:7-alpine > /dev/null
created+=("${identity}-mailhog")
docker run -d --name "${identity}-mailhog" --network "$network" --network-alias mailhog --label pixeldesk.ci="$identity" \
  -p 127.0.0.1:8025:8025 mailhog/mailhog:v1.0.1 > /dev/null

ready=false
for _ in {1..30}; do
  if timeout 3s docker exec "${identity}-db" pg_isready -U libredesk -d libredesk > /dev/null 2>&1 \
    && timeout 3s docker exec "${identity}-redis" redis-cli ping | grep -q PONG \
    && curl --noproxy '*' --connect-timeout 1 --max-time 2 -fsS http://localhost:8025/api/v2/messages > /dev/null 2>&1; then
    ready=true; break
  fi
  sleep 2
done
test "$ready" = true

cp ./libredesk "$runtime/libredesk"
cp config.sample.toml "$runtime/config.toml"
mkdir "$runtime/uploads"
# Only generated CI configuration and the packed binary enter the runtime directory.
common=(--network "$network" --label pixeldesk.ci="$identity" --workdir /work
  --mount "type=bind,src=$runtime,dst=/work"
  --mount type=bind,src=/etc/ssl/certs,dst=/etc/ssl/certs,readonly
  --mount type=bind,src=/usr/share/zoneinfo,dst=/usr/share/zoneinfo,readonly
  -e LIBREDESK_DB__PASSWORD=synthetic-ci-only
  -e LIBREDESK_APP__ENCRYPTION_KEY=SyntheticCIEncryptionKeyOnly1234
  -e LIBREDESK_APP__LOG_LEVEL=info
  -e LIBREDESK_APP__SERVER__DISABLE_SECURE_COOKIES=true
  -e LIBREDESK_SYSTEM_USER_PASSWORD
  -e LIBREDESK_RATE_LIMIT__WIDGET__REQUESTS_PER_MINUTE=100000
  -e LIBREDESK_RATE_LIMIT__PUBLIC__REQUESTS_PER_MINUTE=100000)
test "${#LIBREDESK_SYSTEM_USER_PASSWORD}" -gt 12
metadata="${identity}-metadata"
created+=("$metadata")
version="$(timeout 15s docker run --rm --name "$metadata" "${common[@]}" "$runtime_image" ./libredesk --version)"
expected_version="v0.0.0-ci.${GITHUB_RUN_NUMBER}"
expected_commit="$(git rev-parse --short HEAD)"
[[ "$version" == *"$expected_version (#$expected_commit "* ]]
echo 'Packed binary version and commit metadata verified.'
operation_index=0
for operation in install install upgrade; do
  operation_index=$((operation_index + 1))
  installer="${identity}-lifecycle-${operation_index}"
  created+=("$installer")
  args=(--upgrade --yes)
  if [[ "$operation" == install ]]; then args=(--install --idempotent-install --yes); fi
  timeout 90s docker run --rm --name "$installer" "${common[@]}" "$runtime_image" ./libredesk "${args[@]}" --config /work/config.toml
done
created+=("${identity}-app")
docker run -d --name "${identity}-app" "${common[@]}" -p 127.0.0.1:9000:9000 "$runtime_image" ./libredesk --config /work/config.toml > /dev/null
ready=false
for _ in {1..60}; do
  if curl --noproxy '*' --connect-timeout 1 --max-time 2 -fsS http://localhost:9000/ > /dev/null 2>&1; then ready=true; break; fi
  test "$(docker inspect -f '{{.State.Running}}' "${identity}-app")" = true
  sleep 1
done
test "$ready" = true
# The packed executable starts without source assets. Outbound mail/provider traffic
# cannot leave this internal Docker network, including fixtures with external URLs.
timeout 30m node .github/scripts/run-cypress.mjs e2e
