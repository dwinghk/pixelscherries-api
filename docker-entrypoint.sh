#!/bin/sh
set -eu

# Wait for Postgres and apply the embedded goose migrations before serving.
attempts=0
until /app/migrate up; do
  attempts=$((attempts + 1))
  if [ "$attempts" -ge 30 ]; then
    echo "migration failed after 30 attempts" >&2
    exit 1
  fi
  echo "waiting for database / migration (attempt $attempts); retrying in 2s" >&2
  sleep 2
done

# Optional first-deploy bootstrap: creates the first super admin exactly once
# when BOOTSTRAP_ADMIN_EMAIL and BOOTSTRAP_ADMIN_PASSWORD are both provided.
if [ -n "${BOOTSTRAP_ADMIN_EMAIL:-}" ] || [ -n "${BOOTSTRAP_ADMIN_PASSWORD:-}" ]; then
  /app/bootstrap
fi

exec /app/api
