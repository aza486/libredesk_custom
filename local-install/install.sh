#!/usr/bin/env bash
set -euo pipefail
umask 077
cd -- "$(dirname -- "$0")"
die() { echo "$*" >&2; exit 1; }
case "${1:---fresh}" in
  --fresh) (( $# <= 1 )) || die 'Usage: install.sh --fresh';;
  --restore) shift; exec python3 restore.py "$@";;
  --migration) shift; exec python3 restore.py --interactive "$@";;
  --migrate|--upgrade|--rollback) exec python3 lifecycle.py "$@";;
  *) die 'Expected --fresh, --migration, --migrate, --upgrade, --rollback or --restore';;
esac
[[ $(uname -sm) == 'Linux x86_64' ]] || die 'Linux amd64 required'
for cmd in docker python3 curl gh psql openssl flock; do command -v "$cmd" >/dev/null || die "Missing $cmd"; done
exec 9>.install.lock
flock -n 9 || die 'Installer already running'
docker compose version >/dev/null
[[ -z ${DOCKER_HOST:-} && $(docker context inspect --format '{{.Endpoints.docker.Host}}') == unix://* ]] || die 'Local Docker socket required'
test "$(docker info --format '{{.OSType}}/{{.Architecture}}')" = linux/x86_64 || die 'Local Linux amd64 daemon required'
test -f n8n/certs/custom.crt || die 'Provide n8n/certs/custom.crt'
openssl x509 -in n8n/certs/custom.crt -noout -checkend 0 >/dev/null
digest=$(cat registry-digest.txt)
[[ $digest =~ ^sha256:[0-9a-f]{64}$ ]] || die 'Invalid release digest'
image="ghcr.io/aza486/pixeldesk@$digest"
commit=$(cat release-commit.txt)
[[ $commit =~ ^[0-9a-f]{40}$ ]] || die 'Invalid release commit'
gh attestation verify "oci://$image" --repo aza486/libredesk_custom --signer-workflow aza486/libredesk_custom/.github/workflows/release.yml --source-digest "$commit" --source-ref refs/heads/main --predicate-type https://slsa.dev/provenance/v1 >/dev/null
if [[ ! -e state ]]; then
  [[ ! -e uploads && ! -e config.toml && ! -L config.toml ]] || die 'Existing files require manual restore'
  for kind in container volume network; do
    case "$kind" in
      container) names=(libredesk_app libredesk_db libredesk_redis pg-n8n n8n anonymizer);;
      volume) names=(pg_data n8n_new libredesk-custom_postgres-data libredesk-custom_redis-data);;
      network) names=(libredesk_integrations libredesk-custom_libredesk n8n_n8n_network);;
    esac
    if [[ $kind == container ]]; then
      existing=$(docker container ls -a --format '{{.Names}}')
    else
      existing=$(docker "$kind" ls --format '{{.Name}}')
    fi
    for name in "${names[@]}"; do
      if grep -Fxq "$name" <<< "$existing"; then die "Existing $kind $name requires manual restore"; fi
    done
  done
fi
python3 setup.py init
# Load only installer-generated variables in a clean operator environment.
set -a
# shellcheck disable=SC1091
source state/.env
set +a
export N8N_CA_FILE=./certs/custom.crt
if [[ ! -e config.toml ]]; then ln -s state/config.toml config.toml; fi
[[ $(readlink config.toml) == state/config.toml ]] || die 'Unexpected configuration path'
mkdir -p uploads
core=(docker compose --env-file state/.env -p libredesk-custom -f docker-compose.yml)
stack=(docker compose --env-file state/.env -p n8n -f n8n/docker-compose.yml)
"${core[@]}" config --quiet
"${stack[@]}" config --quiet
"${core[@]}" config --images | grep -Fx "$image" >/dev/null
"${core[@]}" up -d --no-build
for vol in pg_data n8n_new; do docker volume create "$vol" >/dev/null; done
"${stack[@]}" up -d --build
wait_for() {
  for ((i=0;i<60;i++)); do if "$@" >/dev/null 2>&1; then return; fi; sleep 2; done
  die "Readiness failed for $1"
}
wait_for "${stack[@]}" exec -T pg-n8n pg_isready -h 127.0.0.1 -U n8n
python3 setup.py schema
wait_for "${core[@]}" exec -T redis redis-cli ping
wait_for curl -fsS --max-time 4 http://127.0.0.1:9000/
wait_for curl -fsS --max-time 4 http://127.0.0.1:5678/healthz/readiness
wait_for curl -fsS --max-time 4 http://127.0.0.1:8001/openapi.json
"${core[@]}" exec -T app ./libredesk --check-system-tags --config /libredesk/config.toml
echo 'Installation verified. Configure external integrations explicitly.'
