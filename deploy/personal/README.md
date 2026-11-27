# Personal shared AI gateway

This deployment uses the unmodified official New API v1.0.0-rc.52 image, pinned by digest. The fork tracks upstream; it does not contain miaoma-docs source or production secrets.

## Layout

- Server directory: `/opt/new-api`
- Console: `https://ai.43-135-178-253.sslip.io`
- Project API address on the existing private Docker network: `http://new-api:3000/v1`
- Database: `new_api`, owned by the separate `new_api` role in the existing PostgreSQL instance. This role must not be a superuser or own the document database.
- Host port 3001 binds only to 127.0.0.1. PostgreSQL stays off public ports. Existing Caddy supplies HTTPS and immediate stream flushing.
- No Redis is required for this single-instance deployment; application pool is limited to five connections.

## Setup and upgrades

Create a fresh random database password, SESSION_SECRET, and CRYPTO_SECRET on the server. Configure `.env` with mode 0600. The included `.env.example` is illustrative and contains no working credentials. Set TRUSTED_PROXIES to the actual private bridge CIDR. Persist `.env`, `data`, and PostgreSQL data.

Validate with `docker compose config --quiet`, then `docker compose up -d --wait`. Finish administrator setup through loopback before enabling the public Caddy site. Disable RegisterEnabled and PasswordRegisterEnabled in New API, in addition to the proxy registration block. Keep the original project branding and notices.

Use a dedicated relay token per project, restricted to that project's model names. The initial miaoma-docs token is created with zero quota until a provider and its pricing are configured. Store it only in the document backend environment. Never use an administrator access token as a project relay token.

For miaoma-docs, configure AI_GATEWAY_URL, AI_GATEWAY_KEY, AI_MODEL=writing, and AI_ENABLED=false initially. Add an upstream channel with an actual provider API key, map `writing` to a supported text model, configure its actual pricing and token quota, test the channel, then enable AI in the document backend. A consumer chat subscription is not automatically an API credential. Provider keys stay out of git and browser bundles.

Run `backup.sh` before upgrades; use a fixed version and digest for the next image. Validate `/api/status`, `/api/setup`, TLS, login, and request behavior. On rollback retain the previous image and restore its matching database/configuration when a migration is incompatible. Do not blindly downgrade a migrated database.

### Deploying fork features

The model-capability field and CogVideoX adapter require an image built from this fork; an upstream image does not contain these changes. Build the repository Dockerfile for the server architecture (`docker buildx build --platform linux/amd64 --load -t personal/new-api:YOUR_GIT_COMMIT .`), transfer or publish the resulting image, and set `NEW_API_IMAGE=personal/new-api:YOUR_GIT_COMMIT` in the protected server `.env`. The Compose default remains the pinned upstream release when this variable is absent. Keep the chosen image and matching backup for rollback.

Model metadata exposes `capabilities` as an array. The model list/search accepts comma-separated `capabilities` values with ANY matching before pagination; `/api/pricing` exposes the same values for model discovery. Ordinary tags remain independent. Existing metadata starts unclassified, and a metadata update that omits capabilities preserves its saved value.

## Backups and acceptance

Install `backup.sh` under `/opt/new-api` and install the supplied systemd service and timer. Run `systemctl daemon-reload`, `systemctl enable --now new-api-backup.timer` and `systemctl start new-api-backup.service`. Confirm the service finishes successfully. Each completed run publishes a protected directory under `/opt/new-api/backups/new-api-YYYYMMDDTHHMMSSZ/` containing `database.dump` and its matching `config.tar.gz`. The daily job retains completed backups and application log files for fourteen days on the same server. Host loss requires an off-server backup.

For a recovery drill, select a completed backup and extract its configuration only into a protected scratch directory. Create a fresh disposable database owned by `new_api`. The following example assumes a PostgreSQL client connected to the same cluster and a login authorized to assume the gateway role. Set `BACKUP_DIR` to the selected directory. Use a unique disposable database name if `new_api_restore_check` already exists.

```sh
createdb --owner=new_api new_api_restore_check &&
pg_restore --exit-on-error --no-owner --role=new_api --dbname=new_api_restore_check "${BACKUP_DIR:?}/database.dump" &&
psql -X -v ON_ERROR_STOP=1 --dbname=new_api_restore_check <<'SQL'
SET ROLE new_api;
SELECT count(*) FROM users;
SELECT count(*) FROM tokens WHERE name = 'miaoma-docs';
BEGIN;
UPDATE users SET username = username WHERE id = (SELECT min(id) FROM users) RETURNING id;
ROLLBACK;
SQL
```

Compare the restored counts with those at backup time and confirm the update returned one user ID. After inspection, drop only the disposable database created for this drill. Initial acceptance also requires a healthy service, setup complete, PostgreSQL selected, disabled public registration, unauthenticated relay rejection, and persistence across restart. A real model generation check requires an actual configured provider.
