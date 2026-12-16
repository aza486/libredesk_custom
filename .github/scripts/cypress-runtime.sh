#!/usr/bin/env bash
# Future GitHub-hosted CI only. No host configuration or production resources.
set -Eeuo pipefail
phase=initialization
identity=''
runtime=''
network_created=false
created=()
relay_pids=()
mail_ip=''
app_ip=''
declare -A health=()
helper="${BASH_SOURCE[0]%/*}/runtime-ci.py"

runtime_phase() {
  phase="$1"
  printf 'Runtime phase: %s\n' "$phase"
}

runtime_error() {
  local status="$1" line="$2"
  trap - ERR
  printf 'Runtime failure: phase=%s line=%s exit=%s\n' "$phase" "$line" "$status" >&2
  exit "$status"
}

runtime_postgres_sql() {
  local query="$1" limit="${2:-3s}"
  # Fixed synthetic CI credentials, never host/operator PostgreSQL configuration.
  timeout "$limit" docker exec -e PGPASSWORD=synthetic-ci-only -e PGCONNECT_TIMEOUT=2 \
    "${identity}-db" psql -X -w -h 127.0.0.1 -p 5432 -U libredesk -d libredesk \
    -v ON_ERROR_STOP=1 -Atq -c "$query"
}

probe_services() {
  local redis_reply postgres_reply
  # Independent commands: a failed PostgreSQL probe never hides Redis/MailHog.
  health[postgres]=unavailable
  health[redis]=unavailable
  health[mailhog-process]=unavailable
  health[mailhog-direct]=unavailable
  health[mailhog-loopback]=unavailable
  # The image's temporary initialization server listens on Unix sockets only.
  # TCP readiness alone does not prove that our database/login can execute SQL.
  if timeout 3s docker exec "${identity}-db" pg_isready -h 127.0.0.1 -p 5432 -U libredesk -d libredesk > /dev/null 2>&1; then
    if ! postgres_reply="$(runtime_postgres_sql 'SELECT 1;' 2>/dev/null)"; then
      health[postgres]=sql_execution_failed
    elif [[ "$postgres_reply" != 1 ]]; then
      health[postgres]=sql_result_unexpected
    else
      health[postgres]=ready
    fi
  fi
  if redis_reply="$(timeout 3s docker exec "${identity}-redis" redis-cli ping 2>/dev/null)" && [[ "$redis_reply" == PONG ]]; then health[redis]=ready; fi
  if [[ "$(timeout 3s docker inspect -f '{{.State.Running}}' "${identity}-mailhog" 2>/dev/null || true)" == true ]]; then health[mailhog-process]=ready; fi
  if [[ -n "$mail_ip" ]] && curl -4 --noproxy '*' --connect-timeout 1 --max-time 2 -fsS "http://${mail_ip}:8025/api/v2/messages" > /dev/null 2>&1; then health[mailhog-direct]=ready; fi
  if curl -4 --noproxy '*' --connect-timeout 1 --max-time 2 -fsS http://127.0.0.1:8025/api/v2/messages > /dev/null 2>&1; then health[mailhog-loopback]=ready; fi
}

report_health() {
  local service
  for service in postgres redis mailhog-process mailhog-direct mailhog-loopback app-direct app-loopback app-localhost app-no-default-route; do
    printf 'Runtime health: service=%s result=%s\n' "$service" "${health[$service]:-not_attempted}"
  done
}

wait_services() {
  local attempt
  for attempt in {1..30}; do
    probe_services
    if [[ "${health[postgres]} ${health[redis]} ${health[mailhog-process]} ${health[mailhog-direct]} ${health[mailhog-loopback]}" == 'ready ready ready ready ready' ]]; then
      report_health
      return 0
    fi
    if (( attempt == 1 || attempt == 30 )); then report_health; fi
    sleep 2
  done
  return 1
}

start_endpoint() {
  local role="$1" metadata mode address port pid attempt
  runtime_phase "ports-${role}"
  metadata="$(python3 "$helper" endpoint "$identity" "$role")" || return
  read -r mode address <<< "$metadata"
  if [[ "$role" == mailhog ]]; then mail_ip="$address"; else app_ip="$address"; fi
  printf 'Runtime endpoint: role=%s mode=%s\n' "$role" "$mode"
  if [[ "$mode" == relay ]]; then
    python3 "$helper" serve "$identity" "$role" > "$runtime/relay-${role}.log" 2>&1 &
    pid="$!"
    relay_pids+=("$pid")
    port=9000
    if [[ "$role" == mailhog ]]; then port=8025; fi
    for attempt in {1..100}; do
      if ! relay_is_child "$pid"; then break; fi
      if grep -qx "Runtime relay ready: role=${role} bind=127.0.0.1:${port}" "$runtime/relay-${role}.log"; then return 0; fi
      sleep 0.1
    done
    printf 'Runtime relay failed to establish its owned listener: role=%s\n' "$role" >&2
    return 1
  else
    test "$mode" = published
  fi
}

relay_is_child() {
  local pid="$1" child
  while read -r child; do
    if [[ "$child" == "$pid" ]]; then return 0; fi
  done < <(jobs -pr)
  return 1
}

stop_relays() {
  local pid attempt
  for pid in "${relay_pids[@]}"; do
    if relay_is_child "$pid"; then kill -TERM "$pid" 2>/dev/null || true; fi
  done
  for pid in "${relay_pids[@]}"; do
    for attempt in {1..50}; do
      if ! relay_is_child "$pid"; then break; fi
      sleep 0.1
    done
    if relay_is_child "$pid"; then kill -KILL "$pid" 2>/dev/null || true; fi
    wait "$pid" 2>/dev/null || true
  done
}

runtime_exit() {
  local status="$?" role index cleanup_failed=false
  trap - EXIT ERR INT TERM
  set +e
  if (( status != 0 )); then
    printf 'Runtime diagnostics before cleanup: phase=%s exit=%s\n' "$phase" "$status"
    if [[ -n "$identity" ]]; then
      printf 'Runtime diagnostic health recheck:\n'
      probe_services
      report_health
      python3 "$helper" report "$identity"
      for role in 1 2 3; do
        if [[ -f "$runtime/lifecycle-${role}.log" ]]; then
          python3 "$helper" events "$identity" lifecycle < "$runtime/lifecycle-${role}.log"
        fi
      done
    fi
  fi
  runtime_phase cleanup
  stop_relays
  for ((index=${#created[@]}-1; index>=0; index--)); do
    role="${created[$index]}"
    if ! python3 "$helper" remove "$identity" "$role"; then cleanup_failed=true; fi
  done
  if [[ "$network_created" == true ]]; then
    if ! python3 "$helper" remove-network "$identity"; then cleanup_failed=true; fi
  fi
  if [[ -n "$runtime" ]]; then rm -rf -- "$runtime"; fi
  if [[ "$cleanup_failed" == true ]]; then
    printf 'Runtime cleanup: scoped resource removal failed.\n' >&2
    if (( status == 0 )); then status=1; fi
  fi
  if [[ -n "${GITHUB_STEP_SUMMARY:-}" ]]; then
    printf '\nRuntime cleanup: failed=%s; final exit=%s\n' "$cleanup_failed" "$status" >> "$GITHUB_STEP_SUMMARY"
  fi
  printf 'Runtime finished: exit=%s\n' "$status"
  exit "$status"
}

runtime_initialize() {
  python3 "$helper" guard || return
  test "$PWD" = "$GITHUB_WORKSPACE" || return
  identity="pixeldesk-ci-${GITHUB_RUN_ID}-${GITHUB_RUN_ATTEMPT}"
  network="${identity}-net"
  runtime="$(mktemp -d "$RUNNER_TEMP/pixeldesk-runtime.XXXXXX")" || return
  created=()
  network_created=false
  umask 077
  runtime_image="$(awk '$1 == "FROM" { print $2; exit }' Dockerfile)" || return
  [[ "$runtime_image" =~ ^alpine:[0-9]+\.[0-9]+\.[0-9]+$ ]]
}

runtime_pull_image() {
  local image="$1"
  case "$image" in
    pgvector/pgvector:0.8.7-pg17-bookworm|redis:7-alpine|mailhog/mailhog:v1.0.1|"$runtime_image") ;;
    *) return 1 ;;
  esac
  printf 'Runtime image pull: %s\n' "$image"
  timeout 180s docker pull "$image" > "$runtime/image-pull.log" 2>&1
}

runtime_create_network() {
  runtime_phase network-create
  network_created=true  # Also clean a resource created before an interrupted CLI reply.
  docker network create --driver bridge --internal --label pixeldesk.ci="$identity" "$network" > /dev/null 2> "$runtime/docker-error.log" || return
  test "$(docker network inspect -f '{{.Internal}}' "$network")" = true
}

runtime_start_service() {
  local role="$1"
  case "$role" in
    db)
      runtime_phase postgres-start
      created+=(db)
      docker run -d --name "${identity}-db" --network "$network" --network-alias db --label pixeldesk.ci="$identity" \
        -e POSTGRES_USER=libredesk -e POSTGRES_PASSWORD=synthetic-ci-only -e POSTGRES_DB=libredesk \
        pgvector/pgvector:0.8.7-pg17-bookworm > /dev/null 2> "$runtime/docker-error.log" ;;
    redis)
      runtime_phase redis-start
      created+=(redis)
      docker run -d --name "${identity}-redis" --network "$network" --network-alias redis --label pixeldesk.ci="$identity" redis:7-alpine > /dev/null 2> "$runtime/docker-error.log" ;;
    mailhog)
      runtime_phase mailhog-start
      created+=(mailhog)
      docker run -d --name "${identity}-mailhog" --network "$network" --network-alias mailhog --label pixeldesk.ci="$identity" \
        -p 127.0.0.1:8025:8025 mailhog/mailhog:v1.0.1 > /dev/null 2> "$runtime/docker-error.log" ;;
    *) return 1 ;;
  esac
}

runtime_main() {
  trap 'runtime_error "$?" "$LINENO"' ERR
  trap runtime_exit EXIT
  trap 'exit 130' INT
  trap 'exit 143' TERM
  runtime_phase hosted-runner-contract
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
  runtime_initialize

  # Pull before isolation; application and service containers never get an egress network.
  runtime_phase image-pulls
  for image in pgvector/pgvector:0.8.7-pg17-bookworm redis:7-alpine mailhog/mailhog:v1.0.1 "$runtime_image"; do
    runtime_pull_image "$image"
  done
  runtime_create_network
  runtime_start_service db
  runtime_start_service redis
  runtime_start_service mailhog
  start_endpoint mailhog

  runtime_phase service-healthchecks
  wait_services

  runtime_phase runtime-inputs
  cp ./libredesk "$runtime/libredesk"
  cp config.sample.toml "$runtime/config.toml"
  # Explicit synthetic test configuration; the application has no sender fallback.
  sed -i 's/^technical_senders = \[\]$/technical_senders = ["form-sender@example.org"]/' "$runtime/config.toml"
  grep -Fxq 'technical_senders = ["form-sender@example.org"]' "$runtime/config.toml"
  mkdir "$runtime/uploads"
  # Only generated CI configuration and the packed binary enter the runtime directory.
  common=(--network "$network" --label pixeldesk.ci="$identity" --workdir /work
    --mount "type=bind,src=$runtime,dst=/work"
    --mount "type=bind,src=/etc/ssl/certs,dst=/etc/ssl/certs,readonly"
    --mount "type=bind,src=/usr/share/zoneinfo,dst=/usr/share/zoneinfo,readonly"
    -e LIBREDESK_DB__PASSWORD=synthetic-ci-only
    -e LIBREDESK_APP__ENCRYPTION_KEY=SyntheticCIEncryptionKeyOnly1234
    -e LIBREDESK_APP__LOG_LEVEL=info
    -e LIBREDESK_APP__SERVER__DISABLE_SECURE_COOKIES=true
    -e LIBREDESK_SYSTEM_USER_PASSWORD
    -e LIBREDESK_RATE_LIMIT__WIDGET__REQUESTS_PER_MINUTE=100000
    -e LIBREDESK_RATE_LIMIT__PUBLIC__REQUESTS_PER_MINUTE=100000)
  test "${#LIBREDESK_SYSTEM_USER_PASSWORD}" -gt 12
  metadata="${identity}-metadata"
  runtime_phase binary-version
  created+=(metadata)
  version="$(timeout 15s docker run --name "$metadata" "${common[@]}" "$runtime_image" ./libredesk --version 2> "$runtime/docker-error.log")"
  expected_version="v0.0.0-ci.${GITHUB_RUN_NUMBER}"
  expected_commit="$(git rev-parse --short HEAD)"
  [[ "$version" == *"$expected_version (#$expected_commit "* ]]
  echo 'Packed binary version and commit metadata verified.'
  operation_index=0
  for operation in install install upgrade; do
    operation_index=$((operation_index + 1))
    case "$operation_index" in
      1) runtime_phase fresh-install ;;
      2) runtime_phase idempotent-install ;;
      3) runtime_phase upgrade ;;
    esac
    installer="${identity}-lifecycle-${operation_index}"
    created+=("lifecycle-${operation_index}")
    args=(--upgrade --yes)
    if [[ "$operation" == install ]]; then args=(--install --idempotent-install --yes); fi
    timeout 90s docker run --name "$installer" "${common[@]}" "$runtime_image" ./libredesk "${args[@]}" --config /work/config.toml > "$runtime/lifecycle-${operation_index}.log" 2>&1
    printf 'Runtime lifecycle: phase=%s result=success\n' "$phase"
  done
  runtime_phase pixeldesk-server-start
  created+=(app)
  docker run -d --name "${identity}-app" "${common[@]}" -p 127.0.0.1:9000:9000 "$runtime_image" ./libredesk --config /work/config.toml > /dev/null 2> "$runtime/docker-error.log"
  start_endpoint app
  runtime_phase app-network-isolation
  health[app-no-default-route]=unavailable
  docker exec "${identity}-app" sh -c 'set -eu; routes="$(ip route show)"; ! printf "%s\n" "$routes" | grep -q "^default"' > /dev/null 2>&1
  health[app-no-default-route]=ready
  runtime_phase http-readiness
  ready=false
  for _ in {1..60}; do
    health[app-direct]=unavailable
    health[app-loopback]=unavailable
    health[app-localhost]=unavailable
    if curl -4 --noproxy '*' --connect-timeout 1 --max-time 2 -fsS "http://${app_ip}:9000/" > /dev/null 2>&1; then health[app-direct]=ready; fi
    if curl -4 --noproxy '*' --connect-timeout 1 --max-time 2 -fsS http://127.0.0.1:9000/ > /dev/null 2>&1; then health[app-loopback]=ready; fi
    if curl -4 --noproxy '*' --connect-timeout 1 --max-time 2 -fsS http://localhost:9000/ > /dev/null 2>&1; then health[app-localhost]=ready; fi
    if [[ "${health[app-direct]} ${health[app-loopback]} ${health[app-localhost]}" == 'ready ready ready' ]]; then ready=true; break; fi
    test "$(docker inspect -f '{{.State.Running}}' "${identity}-app")" = true
    sleep 1
  done
  report_health
  test "$ready" = true
  # The packed executable starts without source assets. Outbound mail/provider traffic
  # cannot leave this internal Docker network, including fixtures with external URLs.
  runtime_phase cypress-e2e
  NODE_OPTIONS="${NODE_OPTIONS:-} --dns-result-order=ipv4first" timeout 30m node .github/scripts/run-cypress.mjs e2e
}

if [[ "${BASH_SOURCE[0]}" == "$0" ]]; then
  runtime_main
fi
