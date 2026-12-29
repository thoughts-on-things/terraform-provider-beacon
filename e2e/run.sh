#!/usr/bin/env bash
# Boots a real beacon, Minecraft server included, and runs scenario.sh on it.
#
#   e2e/run.sh [image]
#
# Needs Docker, OpenTofu, Go, jq, and access to the Minecraft download hosts.
set -euo pipefail
cd "$(dirname "$0")/.."

image=${1:-ghcr.io/thoughts-on-things/beacon/server:0.88.0}
token="bcn_$(openssl rand -hex 32)"

# The Atlas credentials are placeholders: they skip registering a throwaway
# beacon, and nobody signs in here.
id=$(docker run -d -p 127.0.0.1::3000 \
  -e EULA=TRUE -e VERSION=26.3 -e PUBLIC_APP_URL=http://localhost:3000 \
  -e BOOTSTRAP_ADMIN_USERNAME=e2e \
  -e BEACON_AUTH_CLIENT_ID=e2e -e BEACON_AUTH_CLIENT_SECRET=e2e "$image")

cleanup() {
  local status=$?
  if ((status != 0)); then docker logs --tail 200 "$id" >&2 || true; fi
  docker rm -fv "$id" >/dev/null
}
trap cleanup EXIT

BEACON_URL="http://$(docker port "$id" 3000/tcp | head -1)"
export BEACON_URL BEACON_API_TOKEN="$token"

echo "Waiting for the server to start..."
for ((i = 0; ; i++)); do
  if docker logs "$id" 2>&1 | grep -q 'Done ([0-9.]*s)!'; then break; fi
  if ((i == 100)) || [[ $(docker inspect -f '{{.State.Running}}' "$id") != true ]]; then
    echo "the server didn't start" >&2
    exit 1
  fi
  sleep 3
done

# Tokens are made in the dashboard, behind a Minecraft login. Add an admin and
# their token straight to the database instead: it stores the token's SHA-256.
docker exec -i -u beacon-admin -e TOKEN="$token" "$id" node - <<'EOF'
const { createHash } = require("node:crypto");
const Database = require("/opt/beacon/admin-rpc/apps/admin-rpc/node_modules/better-sqlite3");
const db = new Database("/data/.beacon-state/db/db.sqlite");
const now = Date.now();
const hash = createHash("sha256").update(process.env.TOKEN).digest("hex");
db.prepare("insert into user (id, name, created_at, updated_at) values ('e2e', 'e2e', ?, ?)").run(now, now);
db.prepare(`insert into user_profile (user_id, role, status, created_at, updated_at)
  values ('e2e', 'admin', 'approved', ?, ?)`).run(now, now);
db.prepare(`insert into api_token (id, token_hash, user_id, label, scope, created_at)
  values ('e2e', ?, 'e2e', 'e2e', 'admin', ?)`).run(hash, now);
EOF

e2e/scenario.sh
