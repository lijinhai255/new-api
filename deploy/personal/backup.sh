#!/usr/bin/env bash
set -euo pipefail
cd /opt/new-api
umask 077
mkdir -p backups
pg_admin=$(docker exec miaoma-docs-db printenv POSTGRES_USER)
stamp=$(date -u +%Y%m%dT%H%M%SZ)
stage=$(mktemp -d "backups/.new-api-$stamp.XXXXXXXX")
trap 'rm -rf -- "$stage"' EXIT
docker exec miaoma-docs-db pg_dump -U "$pg_admin" -d new_api -Fc >"$stage/database.dump"
test -s "$stage/database.dump"
# Exclude logs created in the data mount by earlier deployments.
tar --exclude='data/logs' -czf "$stage/config.tar.gz" .env compose.yaml data
mv -T -- "$stage" "backups/new-api-$stamp"

find backups -mindepth 1 -maxdepth 1 -type d -name 'new-api-????????T??????Z' -mmin +20160 -exec rm -rf -- {} +
# Expire backups from the earlier flat layout on the same schedule.
find backups -maxdepth 1 -type f \( -name 'new-api-*.dump' -o -name 'new-api-config-*.tar.gz' \) -mmin +20160 -delete
for log_dir in logs data/logs; do
    if [[ -d "$log_dir" ]]; then
        find "$log_dir" -type f -name 'oneapi-*.log' -mmin +20160 -delete
    fi
done
echo "New API database and configuration backed up: $stamp"
