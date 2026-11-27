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

## Backups and acceptance

Install `backup.sh` under `/opt/new-api` and run it daily with a systemd timer. It retains fourteen days of database dumps and protected configuration on the same server. These backups do not survive loss of this server; copy encrypted backups elsewhere if that is required.

Validate a dump by restoring it into a disposable PostgreSQL database using `pg_restore --no-owner` and comparing table counts. Never run a restore over the document database. Initial acceptance requires a healthy service, setup complete, PostgreSQL selected, disabled public registration, unauthenticated relay rejection, persistence across restart, and a successful isolated restore. Real model generation acceptance requires an actual configured provider; fixture tests are not a substitute.
