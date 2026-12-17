#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
if [ -f .env ]; then echo ".env already exists; refusing to overwrite it." >&2; exit 1; fi
command -v openssl >/dev/null 2>&1 || { echo "openssl is required." >&2; exit 1; }
printf 'New API internal URL [http://new-api:3000]: '
read upstream
upstream=${upstream:-http://new-api:3000}
admin=$(openssl rand -hex 32)
plugin=$(openssl rand -hex 32)
key=$(openssl rand -base64 32 | tr -d '\n')
cat > .env <<ENV
AUDIT_UPSTREAM_URL=$upstream
AUDIT_ADMIN_TOKEN=$admin
AUDIT_PLUGIN_TOKEN=$plugin
AUDIT_ENCRYPTION_KEY=$key
AUDIT_MAX_BODY_BYTES=67108864
AUDIT_MAX_ACTIVE_CAPTURES=4
ENV
chmod 600 .env
echo "Created .env; keep .env and data/ private and back up the encryption key separately."
