# Deployment (UAT and production)

Development is unchanged: the API runs on the host (`make dev`), PostgreSQL runs from `docker-compose.yml` with its port published. UAT and production run the API (and optionally the SvelteKit server) under **pm2**, from versioned release folders. They read their own env file and never the dev `.env`.

The Docker path (`backend/Dockerfile`, `frontend/Dockerfile`, `docker-compose.prod.yml`, `scripts/compose-prod.sh`) is kept as an alternative but no `make` target uses it.

## Files

| File | Purpose |
|---|---|
| `ecosystem.config.cjs` | pm2 process file: `<PM2_NAME>-api` (compiled Go binary) and, with `WITH_WEB=1`, `<PM2_NAME>-web` (`node build/index.js`). Runs from `dist/current`. |
| `scripts/prod-run.sh` | Runs a command with only the variables from `ENV_FILE`, so dev variables cannot leak into pm2 or goose. |
| `.env.prod.example` | Variable names. Copy to `.env.uat` or `.env.prod` (git-ignored). |
| `dist/releases/<TAG>/` | One release: `api`, `migrations/`, and `web/` (SvelteKit build plus production `node_modules`). `TAG` defaults to the short git SHA. |
| `dist/current` | Symlink to the active release. Git-ignored. |

## Host requirements
Go, Node.js 22 and npm (build host only if you build elsewhere and copy `dist/releases/<TAG>`), `goose` (`make setup` installs it), and `pm2` (`npm i -g pm2`). Run `pm2 startup` once so pm2 restarts after a reboot; `make prod-up` runs `pm2 save`.

## Commands

```bash
cp .env.prod.example .env.prod          # fill in DATABASE_URL and the rest
make prod-build   ENV_FILE=.env.prod WITH_WEB=1   # builds dist/releases/<TAG>; WITH_WEB=1 adds the web server
make prod-migrate ENV_FILE=.env.prod              # goose up with that release's migrations
make prod-up      ENV_FILE=.env.prod WITH_WEB=1   # switch dist/current, pm2 startOrReload, pm2 save
make prod-ps | prod-logs | prod-down
```

UAT is the same recipe with `ENV_FILE=.env.uat`. Use a different `PM2_NAME`, `API_PORT`, `WEB_PORT` and database for each environment on one host. Pass the same `WITH_WEB` to `prod-up` every time; without it the web process is not in the process file and `pm2 startOrReload` leaves it as is. `APP_ENV` accepts only `dev` or `prod`; UAT runs as `prod`.

## Launch: DNS, nginx and TLS

Two ways, with the same steps: the monitor (**More, Production**) and `make prod-launch` in a terminal. Both need a person for nginx and certbot, which need root, so an agent run never does it.

**In the monitor.** The Cloudflare token is set once for the whole hive (**More, Production**, Cloudflare), kept in `~/.config/sabit-hive/cloudflare.env` (mode 0600), and never sent back to the browser or into a project. The same view takes the domain (it shows what DNS would change), the `.env.prod` variables (secrets are written, never shown again) and runs the four steps. When all of a project's backlog items are done the status panel offers **Launch to production**. A step that needs root and cannot `sudo` without a password stops and shows the command to run in a terminal. **What is running** scans pm2, the ports, nginx, certificates, DNS and health endpoints for a project (or all projects), including ones deployed by hand. The hive runs its own `scripts/prod-launch.sh` with `PROD_ROOT=<project>`, so projects need no copy of it.

**In a terminal.**

```bash
# in .env.prod: ORIGIN=https://app.example.com, CERTBOT_EMAIL=..., PUBLIC_API_BASE_URL= (empty), optional API_DOMAIN
make prod-launch ENV_FILE=.env.prod WITH_WEB=1
```

The script finds the token in this order: `CLOUDFLARE_API_TOKEN` in the environment, `CF_ENV_FILE`, `.env.cloudflare` in the project (an override, see `.env.cloudflare.example`), then the hive's file. Run it after `make prod-up`, as a user that can `sudo`.

What it does, in order, stopping at the first failure:

1. **Preflight.** `curl`, `jq`, `dig`, `python3`, `nginx`, `certbot` and `sudo` exist, and the API (`127.0.0.1:API_PORT/v1/health`) and, with `WITH_WEB=1`, the web app (`127.0.0.1:WEB_PORT/healthz`) answer.
2. **DNS.** Creates or updates an A record for the hostname in `ORIGIN` (and `API_DOMAIN`) in Cloudflare, pointing at this server's public IPv4 (`SERVER_IP` overrides the detection). The zone is the longest zone name the hostname ends with, or `CLOUDFLARE_ZONE_ID`. The first launch sets the record DNS-only and waits until 1.1.1.1 answers with the address (`DNS_WAIT_SECONDS`, default 300), so Let's Encrypt reaches this server directly. A CNAME with the same name stops the launch.
3. **nginx.** Writes `/etc/nginx/sites-available/<host>` from `infra/nginx/app.conf.tmpl`, links it, runs `nginx -t` and reloads. `/v1/` goes to the API, everything else to the web app (to the API when `WITH_WEB` is not set), and `API_DOMAIN` serves only the API. Before a certificate exists only the port 80 block is written. A site file the script did not write (no `SABIT-PROD-LAUNCH` marker) is never replaced, and a failed `nginx -t` restores the previous file. The backup of the previous file is kept in `/etc/nginx/sabit-launch-backup/`, never beside the site: some servers include everything in `sites-available`, where a copy would declare the same `limit_req_zone` twice.
4. **Certificate.** `certbot certonly --webroot` for every hostname into `/etc/letsencrypt/live/<host>`, with `CERTBOT_EMAIL`, `--keep-until-expiring` and a deploy hook that reloads nginx. The certbot timer renews it; both server blocks keep `/.well-known/acme-challenge/`, so renewal also works behind the Cloudflare proxy. Then the full HTTPS site is written.
5. **Proxy.** With `CF_PROXIED=true` (default) the record is switched to proxied, and the zone's SSL mode is checked: it must be **Full (strict)**. The script only warns, because the mode applies to the whole zone. `CF_PROXIED=false` keeps it DNS-only.
6. **Check.** `https://<host>/v1/health` (and `/healthz` with `WITH_WEB=1`, and `API_DOMAIN`) must return 200.

Each step runs alone with `STEP=dns|nginx|cert|check`, and `STEP=render` prints the nginx file without changing anything. Everything can be run again: records are updated in place, the certificate is kept until it is due, and the site file is rewritten from the template. Change the template, not `/etc/nginx`.

**Names nginx limits.** nginx refuses a variable name over 46 characters (`variables_hash_bucket_size 64`). The site named its websocket variable after the whole domain, so `pm-officer.sabitcommunity.org` (48) made `nginx -t` fail for the whole server; it now uses `sabit_up_` and 8 hex digits. Server names over about 46 characters need `server_names_hash_bucket_size 128;` in the `http` block of `nginx.conf` (the script prints a note). When `nginx -t` fails, the script restores the previous file and runs it again: if it still fails, the fault is in the server's other files and it says so.

**Uploads.** nginx limits the request body (`MAX_BODY`, default 10m) and how long it waits for the API (`PROXY_TIMEOUT`, default 60s). An app that takes uploads needs `MAX_BODY` above its largest file and a longer `PROXY_TIMEOUT` (for example 201m and 10m for 200 MiB videos); over 50m the body is streamed to the API instead of being spooled by nginx. Rerun the nginx step after changing them.

**When a step says it worked but the site returns 502.** pm2 reports success for a process that then crashes. The Release step waits for the API port and fails with the process's last log line if it never listens. The scan shows the same line for any process that is not online (for example a variable the app needs in production that `.env.prod` lacks). The form lists variables found in `.env.example` but missing from `.env.prod.example` so they are not forgotten.

The token is never in `.env.prod`, because pm2 passes every variable of that file to the API. The `proxy` step turns the Cloudflare proxy on for the records without touching anything else.

## Web app (SvelteKit)
- Opt in with `WITH_WEB=1`. pm2 starts it with `PORT=WEB_PORT` and `HOST=WEB_BIND` (default `127.0.0.1:3000`).
- `ORIGIN` must equal the public URL users type (scheme, host, port). SvelteKit rejects form POSTs otherwise.
- Two API URLs: the browser uses `PUBLIC_API_BASE_URL` (empty means same origin, with a reverse proxy sending `/v1` to the API and everything else to the web app, which also avoids CORS). Server-side code uses `API_INTERNAL_URL` (`http://127.0.0.1:<API_PORT>`). Read them through `$env/dynamic/public` and `$env/dynamic/private`. These are read at runtime, so one build works in every environment.
- Health: `GET /healthz` returns `ok`.
- The adapter is `adapter-node`. Dev (`vite dev`) is not affected.

## Release order
1. `prod-build` creates `dist/releases/<TAG>`. Do not reuse a tag for different code.
2. `prod-migrate`. Migrations must be backward compatible with the previous release, because the old API keeps serving until step 3.
3. `prod-up` points `dist/current` at the new release and reloads pm2. Check `make prod-ps` shows `online` and `curl http://127.0.0.1:<API_PORT>/v1/health` returns ok.
4. Roll back with `make prod-up TAG=<previous>` (no rebuild). A schema rollback is a new forward migration, not `down`, unless the user decides otherwise.
5. Delete old releases by hand when no longer needed. Nothing prunes `dist/releases`.

## Limits of this setup
- pm2 `startOrReload` restarts the API process with a short gap. It is not zero-downtime; `exec_mode: cluster` does not apply to a Go binary.
- The API listens on all interfaces (`PORT`). Restrict it with a firewall or a reverse proxy; there is no bind-address variable.
- pm2 does not harden the process (no read-only filesystem, no dropped capabilities). Run it as a non-root user.

## Not covered (TBD-important, decide per project)
CI pipeline and artifact storage, secrets store (env files are the minimum), database backups and managed-database choice, metrics and log shipping (pm2 logs are in `~/.pm2/logs`; add `pm2-logrotate`). Record each decision in an ADR when it is made.
