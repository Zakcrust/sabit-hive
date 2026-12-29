---
title: Commands and API
section: Reference
order: 2
summary: The make targets of the hive and of a project, the scheduler's flags and the monitor's HTTP API.
---
## Hive commands

Run these from the hive repository.

| Command | Does |
|---|---|
| `make hive` | Team plus monitor on `127.0.0.1:7777` |
| `make hive-monitor` | Monitor only, starts no agents and no Telegram bot |
| `make hive-install`, `hive-uninstall` | Install or remove the background service |
| `make hive-start`, `hive-stop`, `hive-restart`, `hive-status`, `hive-logs` | Control the service. `hive-restart` rebuilds first |
| `make hive-test` | Vet and test the scheduler with `-race`, against fake runners. Spends no credits |
| `make browser-setup`, `browser-check`, `browser-test` | The headless browser, see [Headless browser](browser.html) |
| `make backlog` | List backlog items by stage, owner and status |
| `make trace-check` | Fail when a requirement is not linked to its mockups, operations and tests |

Run one agent by hand with `kiro-cli chat --agent swarm-ba` (or `agy --agent swarm-ba`) and name the backlog item in your first message.

## Scheduler flags

From `tools/swarm`: `go run . --root ../.. --addr 127.0.0.1:7777 [--no-run] [--runner auto|agy|kiro] [--email-test]`.

| Flag | Meaning |
|---|---|
| `--root` | The hive repository |
| `--addr` | Listen address. A non-loopback address needs `SWARM_TOKEN` |
| `--no-run` | Monitor only |
| `--runner` | The agent CLI: `auto`, `agy` or `kiro` (also `SWARM_RUNNER`) |
| `--email-test` | Send a test notification with the `SWARM_SMTP_*` settings and exit |

## Project commands

Run these inside a software project folder.

| Command | Does |
|---|---|
| `make setup` | Install dependencies, tools and git hooks |
| `make dev` | API on `PORT` and web on `WEB_PORT` |
| `make db-up`, `migrate-up`, `migrate-down`, `migrate-new NAME=…` | Database and migrations |
| `make gen` | sqlc and TypeScript API types from `openapi.yaml` |
| `make db-ddl`, `db-ddl-check` | Dump the schema, fail if it differs from the migrated database |
| `make lint`, `make test` | Both sides |
| `make docs-lint`, `docs-serve` | Lint the OpenAPI file, browse it at `localhost:8081` |
| `make mockups-index` | Rebuild `docs/design/mockups/INDEX.md` |
| `make doc-text`, `doc-shots` | Read a running page as text, take user-doc screenshots |
| `make verify` | The definition-of-done gate. `STRICT=1` makes a skipped database check fail |
| `make prod-build`, `prod-migrate`, `prod-up`, `prod-down`, `prod-logs`, `prod-ps` | Release to pm2 |
| `make prod-launch` | Put the release on its domain: Cloudflare DNS, nginx, certbot certificate, HTTPS check (`STEP=dns\|nginx\|cert\|check\|render`) |

## HTTP API

The monitor is a client of this API. Write requests need the header `X-Swarm: 1`, and the Host header is checked. Behind a token, open `/?token=…` once.

| Method and path | Does |
|---|---|
| `GET /api/presets` | The presets and their pipelines |
| `GET /api/projects` | Projects with counts, plus the agent CLI's state |
| `POST /api/projects` | Create a project. Body: `name`, `preset` |
| `GET /api/projects/{p}/state` | Items, agents, goals, alerts and settings |
| `GET /api/projects/{p}/events` | Recent events (`?limit=`) |
| `GET /api/projects/{p}/stream` | Live events (server-sent events) |
| `GET /api/projects/{p}/runs/{id}` | One run |
| `GET /api/projects/{p}/docs`, `/docs/file` | The Docs tab's files |
| `POST /api/projects/{p}/goals` | Add a goal. Body: `text`, `mode` |
| `POST /api/projects/{p}/goals/{file}/retry` | Retry a stuck goal |
| `POST /api/projects/{p}/escalations/{id}/answer` | Reply to an escalation |
| `POST /api/projects/{p}/pause`, `/resume`, `/setup` | Control a project |
| `POST /api/projects/{p}/delete` | Remove or purge |
| `GET /api/notifications` | The email list and SMTP state (never the password) |
| `POST /api/notifications/subscribers` | Add an address. Edit, delete and test are under `/subscribers/{id}` |
| `GET /api/browser`, `POST /api/browser/check` | The headless browser's state, and a fresh check |
| `GET /api/cloudflare`, `POST /api/cloudflare`, `POST /api/cloudflare/delete` | The hive's Cloudflare token: state (never the token), save after Cloudflare accepts it, remove |
| `GET /api/projects/{p}/prod` | The production view: environment fields (secrets masked), domain, steps, last scan, last job |
| `POST /api/projects/{p}/prod/env`, `/prod/domain` | Write `.env.prod`; set the domain and get the DNS plan |
| `POST /api/projects/{p}/prod/run`, `/prod/cancel`, `GET /prod/job` | Run a launch step (`release`, `dns`, `cert`, `finish` or `all`; needs the domain typed), stop it, read its log |
| `GET /api/projects/{p}/prod/scan`, `GET /api/prod/scan` | What is running for one project, or for all |
