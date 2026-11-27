#!/usr/bin/env bash
set -euo pipefail
cd /opt/new-api
umask 077
mkdir -p backups
pg_admin=$(docker exec miaoma-docs-db printenv POSTGRES_USER)
stamp=$(date -u +%Y%m%dT%H%M%SZ)
target="backups/new-api-$stamp.dump"
docker exec miaoma-docs-db pg_dump -U "$pg_admin" -d new_api -Fc >"$target.tmp"
test -s "$target.tmp"
mv "$target.tmp" "$target"
# Protected configuration contains database credentials and encryption secrets.
# Restore these alongside the dump; do not publish this archive.
tar -czf "backups/new-api-config-$stamp.tar.gz" .env compose.yaml data
find backups -type f -mtime +14 -delete
echo "New API database and configuration backed up: $stamp"
