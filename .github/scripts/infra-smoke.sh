#!/usr/bin/env bash
# Manual GitHub-hosted infrastructure acceptance; no PixelDesk application build.
set -Eeuo pipefail
# shellcheck source=.github/scripts/cypress-runtime.sh
source "${BASH_SOURCE[0]%/*}/cypress-runtime.sh"
failures=0

smoke_check() {
  local name="$1" result
  shift
  runtime_phase "smoke-${name}"
  if "$@"; then
    result=passed
  else
    result=failed
    failures=$((failures + 1))
  fi
  printf 'Infrastructure check: name=%s result=%s\n' "$name" "$result"
  if [[ -n "${GITHUB_STEP_SUMMARY:-}" ]]; then
    printf '| %s | %s |\n' "$name" "$result" >> "$GITHUB_STEP_SUMMARY"
  fi
}

smoke_pgvector() {
  local reply
  if ! reply="$(runtime_postgres_sql "CREATE EXTENSION IF NOT EXISTS vector; SELECT '[1,2,3]'::vector <-> '[1,2,3]'::vector;" 10s 2>/dev/null)"; then
    printf 'Infrastructure pgvector: category=sql_execution_failed\n' >&2
    return 1
  fi
  if [[ "$reply" != 0 ]]; then
    printf 'Infrastructure pgvector: category=sql_result_unexpected\n' >&2
    return 1
  fi
}

smoke_start_peer() {
  created+=(app)
  # Deliberately omit -p: exercise the existing missing-publication relay path.
  docker run -d --name "${identity}-app" --network "$network" --label pixeldesk.ci="$identity" \
    --mount "type=bind,src=$runtime,dst=/work,readonly" "$runtime_image" /work/infra-http > /dev/null 2> "$runtime/docker-error.log" || return
  start_endpoint app
}

smoke_http_ready() {
  local attempt
  for attempt in {1..20}; do
    if python3 .github/scripts/infra-probes.py http; then return 0; fi
    sleep 1
  done
  return 1
}

smoke_isolation() {
  local decoy_ip
  # Only synthetic decoy uses the existing default bridge, with no published ports.
  # It shares neither the internal network nor application/service resources.
  created+=(metadata)
  docker run -d --name "${identity}-metadata" --network bridge --label pixeldesk.ci="$identity" \
    --mount "type=bind,src=$runtime,dst=/work,readonly" "$runtime_image" /work/infra-http > /dev/null 2> "$runtime/docker-error.log" || return
  decoy_ip="$(docker inspect -f '{{.NetworkSettings.Networks.bridge.IPAddress}}' "${identity}-metadata")" || return
  # Host reachability is a positive control; the in-container probe validates IP.
  [[ "$decoy_ip" =~ ^172\.[0-9]+\.[0-9]+\.[0-9]+$ || "$decoy_ip" =~ ^10\.[0-9]+\.[0-9]+\.[0-9]+$ || "$decoy_ip" =~ ^192\.168\.[0-9]+\.[0-9]+$ ]] || return 1
  local ready=false attempt
  for attempt in {1..20}; do
    if curl -4 --noproxy '*' --connect-timeout 1 --max-time 2 -fsS "http://${decoy_ip}:9000/" > /dev/null 2>&1; then ready=true; break; fi
    sleep 0.1
  done
  test "$ready" = true || return
  # Expand routes only in the container; ShellCheck 0.9 does not recognize sh -c through timeout.
  # shellcheck disable=SC2016
  timeout 10s docker exec "${identity}-app" sh -c 'set -eu; routes="$(ip -4 route show; ip -6 route show)"; ! printf "%s\n" "$routes" | grep -q "^default"' > /dev/null 2>&1 || return
  timeout 10s docker exec "${identity}-app" /work/infra-http --blocked "$decoy_ip" > /dev/null 2>&1
}

smoke_main() {
  # Abort before any host mutation/socket/Docker request unless the shared guard passes.
  python3 "$helper" guard
  test "$PWD" = "$GITHUB_WORKSPACE"
  trap 'runtime_error "$?" "$LINENO"' ERR
  trap runtime_exit EXIT
  trap 'exit 130' INT
  trap 'exit 143' TERM
  runtime_initialize
  if [[ -n "${GITHUB_STEP_SUMMARY:-}" ]]; then
    printf '## Infrastructure smoke\n\n| Check | Result |\n| --- | --- |\n' >> "$GITHUB_STEP_SUMMARY"
  fi
  # All image pulls run independently; acquisition failure is never hidden.
  local image
  for image in pgvector/pgvector:0.8.7-pg17-bookworm redis:7-alpine mailhog/mailhog:v1.0.1 "$runtime_image"; do
    smoke_check "image-${image}" runtime_pull_image "$image"
  done
  smoke_check network runtime_create_network
  smoke_check postgres-start runtime_start_service db
  smoke_check redis-start runtime_start_service redis
  smoke_check mailhog-start runtime_start_service mailhog
  smoke_check mailhog-endpoint start_endpoint mailhog
  smoke_check services-ready wait_services
  smoke_check pgvector smoke_pgvector
  smoke_check smtp python3 .github/scripts/infra-probes.py smtp
  # Single standard-library file only: no project dependencies/application/assets.
  smoke_check synthetic-peer-build env CGO_ENABLED=0 GOOS=linux GOARCH=amd64 \
    go build -mod=readonly -o "$runtime/infra-http" .github/scripts/infra-http.go
  smoke_check synthetic-peer smoke_start_peer
  smoke_check service-dns-and-tcp timeout 10s docker exec "${identity}-app" /work/infra-http --services
  smoke_check ports-and-topology python3 .github/scripts/infra-probes.py ports
  smoke_check http smoke_http_ready
  smoke_check websocket python3 .github/scripts/infra-probes.py websocket
  smoke_check network-isolation smoke_isolation
  smoke_check electron timeout 5m env NODE_OPTIONS="${NODE_OPTIONS:-} --dns-result-order=ipv4first" \
    node .github/scripts/infra-cypress.cjs "$runtime"
  printf 'Infrastructure summary: failed=%s\n' "$failures"
  test "$failures" -eq 0
}

if [[ "${BASH_SOURCE[0]}" == "$0" ]]; then
  smoke_main
fi
