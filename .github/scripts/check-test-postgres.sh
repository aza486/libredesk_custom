#!/usr/bin/env bash
# CI-only, read-only readiness checks. Never probe a developer/production database.
set -euo pipefail

if [[ "${GITHUB_ACTIONS:-}" != true || "${RUNNER_ENVIRONMENT:-}" != github-hosted || "${RUNNER_OS:-}" != Linux || "${RUNNER_ARCH:-}" != X64 ]]; then
  echo 'PostgreSQL preflight is restricted to GitHub-hosted Linux AMD64 jobs.' >&2
  exit 1
fi

case "${1:-}" in
  general)
    dsn="${LIBREDESK_TEST_DB_DSN:?Missing synthetic general test DSN}"
    database=libredesk
    ;;
  learning)
    dsn="${LIBREDESK_LEARNING_TEST_DSN:?Missing explicit isolated learning DSN}"
    database=learning_test
    ;;
  *) echo 'Expected general or learning suite.' >&2; exit 1 ;;
esac

# Reject host overrides, alternative databases and all non-synthetic credentials.
# No connection is attempted until this exact CI-only contract has been checked.
python3 - "$1" <<'PY'
import os
import sys
from urllib.parse import parse_qs, urlsplit

learning = sys.argv[1] == "learning"
key = "LIBREDESK_LEARNING_TEST_DSN" if learning else "LIBREDESK_TEST_DB_DSN"
try:
    target = urlsplit(os.environ[key])
    valid = (
        target.scheme == "postgres"
        and target.hostname == "127.0.0.1"
        and target.port == (55437 if learning else 5432)
        and target.path == ("/learning_test" if learning else "/libredesk")
        and target.username == "libredesk"
        and target.password == "synthetic-ci-only"
        and not target.fragment
        and parse_qs(target.query, keep_blank_values=True) == {"sslmode": ["disable"], "connect_timeout": ["3"]}
    )
except (KeyError, ValueError):
    valid = False
if not valid:
    raise SystemExit("Refusing database preflight outside the exact synthetic CI contract")
PY

command -v psql > /dev/null
ready=false
for _ in {1..12}; do
  if timeout 5s psql "$dsn" -XAt -v ON_ERROR_STOP=1 -c 'SELECT 1' > /dev/null 2>&1; then
    ready=true
    break
  fi
  sleep 2
done
if [[ "$ready" != true ]]; then
  echo 'Synthetic CI database did not become ready within the bounded wait.' >&2
  exit 1
fi

server="$(psql "$dsn" -XAt -v ON_ERROR_STOP=1 -c 'SHOW server_version_num')"
extension="$(psql "$dsn" -XAt -v ON_ERROR_STOP=1 -c "SELECT default_version FROM pg_available_extensions WHERE name = 'vector'")"
actual_database="$(psql "$dsn" -XAt -v ON_ERROR_STOP=1 -c 'SELECT current_database()')"
[[ "$server" =~ ^17[0-9]{4}$ && "$extension" == 0.8.7 && "$actual_database" == "$database" ]]
echo "PostgreSQL 17 / pgvector 0.8.7 available; ${database} is ready. Test helpers initialize schemas."
