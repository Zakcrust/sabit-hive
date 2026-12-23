# Sabit Hive

Sabit Hive runs teams of AI agents that work on their own. The default team, `software-engineering`, builds software with nine agents: a product owner, business analyst, designer, architect, backend and frontend developers, QA, a technical writer for end-user docs, and an executor that carries out your replies to escalations. You give it a goal. It plans, specifies, designs, builds, verifies and documents, and it stops to ask you only when something is urgent. A web monitor (and optional Telegram bot) shows every message, tool call and handoff as it happens. Other **presets** bring other teams: a thesis writer, a legacy-system migrator, a content studio, and the software team with forward-deployed engineering added (see [Presets](#presets)).

Full documentation and a user manual, with screenshots: <https://zakcrust.github.io/sabit-hive/> (source in `site/`, how to rebuild it in [site/src/extending.md](site/src/extending.md)).

It is built on [Antigravity CLI](https://antigravity.google) (`agy`) or [Kiro CLI](https://kiro.dev) (`kiro-cli`), and on a spec-first Go + SvelteKit project template (described in the second half of this file). Sabit Hive is made for [Sabit](https://sabitcommunity.org).

## How it works

```
goal ─▶ PO plans backlog items
        │
 item:  spec ─▶ mockup ─▶ api ─▶ build ─▶ verify ─▶ uat ─▶ userdocs ─▶ done
        BA      UX        architect  backend   QA       PO      tech writer
                                     frontend            (signs off for you)
```

0. You create a **project** in the monitor. It is a copy of the template in `~/sabit-hive-project/<name>`, with its own backlog, git repo and ports. See `.agents/docs/projects.md`.
1. You add a **goal** to a project in the monitor.
2. A small scheduler (plain Go, no model calls) reads `docs/backlog/` and starts the agent that owns the next step as its own `agy -p` (or `kiro-cli chat`) process.
3. Each agent reads its backlog item, does its part, appends a handoff row, and sets the item's `stage`, `owner` and `status`. The backlog file is the only channel between agents.
4. `swarm-po` approves requirements, mockups, ADRs and UAT on your behalf, after reading the actual files. `swarm-qa` independently runs `make verify STRICT=1`.
5. Decisions the team makes for you are recorded in `docs/decisions/`, with guesses marked as assumptions.

## The team

| Agent | Does | Writes only to |
|---|---|---|
| `swarm-po` | Plans goals, routes questions, approves each stage for you, escalates | `docs/backlog/`, `docs/decisions/`, status lines of reviewed docs |
| `swarm-ba` | Requirement with numbered acceptance criteria | `docs/requirements/` |
| `swarm-ux` | `DESIGN.md` direction and HTML mockups at 360 / 768 / 1280 px | `DESIGN.md`, `docs/design/` |
| `swarm-architect` | ERD, migrations, diagrams, OpenAPI contract, ADRs | `docs/api`, `docs/database`, `docs/diagrams`, `docs/adr`, `backend/db/migrations` |
| `swarm-backend` | Go code, tests first | `backend/` (not migrations) |
| `swarm-frontend` | Svelte code from the mockups and generated API types | `frontend/` (not `schema.d.ts`) |
| `swarm-qa` | Independent verification, traceability, UAT evidence. Never fixes product code | `docs/backlog/reports/`, test files |
| `swarm-tech-writer` | Handbook, tutorials, FAQ, release notes, checked against a running build | `docs/user/` |
| `swarm-master` | Carries out your reply to an escalation: deploy, migration, environment fix, credentials into `.env*`. Never force-pushes or deletes volumes | backlog item, `docs/decisions/`, `.env`, `.env.uat`, `.env.prod` |

Write scopes and safety rules are defined in `.agents/agents/*/agent.md` (for Antigravity, with explicit `tools:` in YAML frontmatter) and `.kiro/agents/*.json` (for Kiro). Agent ids and `tools/swarm/` keep the older name `swarm`; the product name is Sabit Hive.

## Presets

A preset decides what a project is made from: the template, the agents, the stages an item moves through and what is held for you. Pick one when you create a project in the monitor. The default is `software-engineering`; a project keeps its preset. Files and the full format: `.agents/docs/presets.md`.

| Preset | For | Team | Pipelines |
|---|---|---|---|
| `software-engineering` | Spec-first Go + SvelteKit software | `po`, `ba`, `ux`, `architect`, `backend`, `frontend`, `qa`, `tech-writer`, `master` | `spec`, `patch` |
| `software-engineering-fde` | The same, plus forward-deployed engineering (adapted from [senior-fde](https://github.com/Harrypatria/senior-fde), MIT): discovery questions (E9) when core facts are missing, recon of existing code and outside services, integration rules, live verification against the running backend (`make live-verify`), and a handoff note | The same nine | `spec` (adds `discover`, `recon`), `patch` |
| `thesis` | Writing, importing, editing and formatting a thesis as a Word file that opens without repair, and finding and fixing its gaps with sourced research | `chair`, `author`, `typesetter`, `checker`, `auditor`, `researcher` | `import`, `write`, `gaps`, `edit`, `format` |
| `legacy-migration` | Moving a legacy system to newer technology while keeping it the same: requirements with evidence, UI and API recorded and compared, every legacy part traced to a verified requirement | `lead`, `archaeologist`, `recorder`, `architect`, `builder`, `parity` | `survey`, `migrate`, `fix` |
| `content-studio` | Sourced research, market reports and Remotion video | `editor`, `researcher`, `analyst`, `writer`, `producer`, `reviewer` | `video`, `report`, `revise` |

Things a preset can add to the monitor:

- **Files tab:** upload slots the preset declares (`uploads`). The thesis preset takes your `.docx` and your formatting rules (PDF with selectable text, Markdown, text, Word, or pasted text). Uploads are checked against their type, never overwrite a file, and show progress.
- **Output tab:** the files the team produced (`outputs`), with a download for each and a preview: a `.docx` is drawn page by page in a sandboxed frame (it approximates Word), text as text.
- **A different team:** `routerEscalations` sends the reply to an escalation such as E9 to the router, and `overlay` lets a preset reuse another preset's template.

To add a preset, see "Adding a preset" in `.agents/docs/presets.md`. `software-engineering-fde` is generated from `software-engineering` by `python3 presets/software-engineering-fde/sync.py`; run it after changing a software agent. Some presets need tools at project setup: the thesis preset a Python virtual environment with `python-docx`, the legacy-migration preset `npm` and a Playwright Chromium.

## Requirements

- [Antigravity CLI](https://antigravity.google) (`agy`, authenticated) **or** [Kiro CLI](https://kiro.dev) 3.x (`kiro-cli login`). Set `SWARM_RUNNER=auto|agy|kiro` (or `--runner`), and `SWARM_AGY_BIN` / `SWARM_KIRO_BIN` if not on `PATH`.
- Go 1.23 or newer for the scheduler; Go 1.24, Node.js 22, npm and Docker for the application the agents build.
- `make`, `git`, `python3`.

## Quick start

```bash
make hive            # starts the team and the monitor
```

Projects are created in `~/sabit-hive-project`, which the hive creates on start (change `projectsDir` in `swarm.config.json`; `~`, absolute, and repository-relative paths work). Open <http://127.0.0.1:7777>, choose **New project**, name it, then **New goal** and describe what you want built. Creating a project installs its dependencies and creates its database in the shared PostgreSQL; agents start when that finishes. Watch the **Board**. Nothing else is needed until the header says **Needs you**.

## Run as a background service

Run Sabit Hive as a daemon on Linux (systemd user unit) or macOS (launchd agent). It runs as you, because the agents use your logged-in `agy` CLI.

```bash
make hive-install    # builds, installs, starts, and starts again at login
make hive-status
make hive-logs
make hive-restart    # rebuilds first: git pull && make hive-restart
make hive-uninstall  # removes the service, keeps your settings
```

Settings live in `~/.config/sabit-hive/env` (created on install; restart after editing). `PATH` is copied from the shell that ran the install, so `agy` (or `kiro-cli`), `go`, `node`, `docker` and `make` must be on it. Other keys: `HIVE_ADDR` (default `127.0.0.1:7777`), `HIVE_ARGS` (for example `--no-run`), `SWARM_TOKEN`, `SWARM_RUNNER`, `SWARM_AGY_BIN`, `SWARM_KIRO_BIN`. The service restarts itself after a crash. Logs are in `~/.local/state/sabit-hive/hive.log` on Linux and `~/Library/Logs/sabit-hive.log` on macOS. A service started with credits uncapped keeps spending them, so set `maxCredits` first.

On Linux the service stops at logout unless lingering is on: `sudo loginctl enable-linger $USER`. The install prints this when it applies. The macOS branch has not been run on a Mac.

## Put it behind nginx with a login

`infra/nginx/hive.sabitcommunity.org.conf` serves the monitor at a domain over HTTPS with HTTP basic auth, in front of the hive on `127.0.0.1:7777`. The install steps are at the top of the file. In short:

```bash
sudo infra/nginx/htpasswd.sh <username>   # asks for a password (12+ characters), stores only its hash in /etc/nginx/hive.htpasswd
sudo certbot certonly --webroot -w /var/www/certbot -d hive.sabitcommunity.org
sudo cp infra/nginx/hive.sabitcommunity.org.conf /etc/nginx/sites-available/hive.sabitcommunity.org
sudo ln -s ../sites-available/hive.sabitcommunity.org /etc/nginx/sites-enabled/ && sudo nginx -t && sudo systemctl reload nginx
```

Run `htpasswd.sh` again with another name to add a user, or with the same name to change the password. The config sends `Host: 127.0.0.1:7777` upstream because the hive refuses other host names, and turns buffering off so the live feed arrives as it happens. Everything else is limited to a 1 MB body; the Files tab's `/api/projects/<name>/uploads/` paths have their own location with a 260 MB limit and a 10 minute timeout, so a thesis uploads. If you installed the config earlier, copy it again and reload nginx, or large uploads fail with HTTP 413. Anyone who logs in can start agents that run shell commands as you, so use a long password and keep the hive itself on loopback.

Other ways to run it:

| Command | Does |
|---|---|
| `make hive` | Team plus monitor on `127.0.0.1:7777` (plus Telegram bot if configured) |
| `make hive-monitor` | Monitor only: reads every project's backlog and event log, starts no agents and no Telegram bot |
| `make hive-test` | Tests the scheduler and the monitor against fake `agy` and `kiro-cli` runners. Spends no credits |
| `make backlog` | Lists backlog items by stage, owner and status |
| `make trace-check` | Fails when a requirement is not linked to its mockups, operations and tests |
| `agy --agent swarm-ba` | Run one agent by hand (`kiro-cli chat --agent swarm-ba` for Kiro); name the backlog item in your first message |

Flags (run from `tools/swarm`): `go run . --root ../.. --addr 127.0.0.1:7777 [--no-run] [--runner auto|agy|kiro]`.

## The monitor

- **Header:** the project switcher, a status pill (`Working`, `Needs you`, `Paused`, `Setting up`, `Idle`), **Pause** or **Resume**, **New goal**, and **More** (new project, manage or remove a project, email notifications, a browser check, and a link to the documentation). An amber dot on **More** appears only when the headless browser fails its check.
- **Status panel:** one sentence on where things stand and what to do about it ("BL-004 needs your decision", "frontend is working", "Setup failed"), with the button that acts on it. It also shows progress, the credits used and a strip of stages: choose a stage to filter the board.
- **Board** (the home view): every backlog item as a card, grouped by who has to act next: **Needs you** (the reply box is on the card), **Working now**, **Up next** and **Done**. A card shows a plain status, its stage and step, its owner, the last handoff and its history. Cards update in place, so a half-typed reply or an open history survives every refresh.
- **Team:** what each agent is doing now. Selecting one opens Activity filtered to it.
- **Activity:** every message, tool call and result, handoff, question, answer and escalation, live, as Events, Tasks or Tool calls. Filter by agent, item or run.
- **Interactions:** a graph and a table of who handed work to or asked whom.
- **Decisions:** the records in `docs/decisions/`. Review these to see what the team assumed.
- **Docs:** everything the team wrote, read-only, rendered in the page: requirements, a backlog board, the brief and design system, a mockup gallery, the ERD and other Mermaid diagrams, the API file, decisions, ADRs and user docs. Search filters by title or path. Mermaid is drawn by a bundled copy of the library (`tools/swarm/vendor/`, MIT) in a sandboxed frame with no network access.
- **Page and mockup sizes:** an HTML page or mockup opens at an exact device size. **360**, **768** and **1280** lay the page out at that real width (and a device-like height), so its responsive layout is the one that device gets, and scale the frame down to fit the panel. **All** shows the three together (stacked when side by side would be too small), **Width** takes any size from 280 to 2560 px, **Actual size** shows 100% and scrolls, and **Fit** follows the panel.
- **Files** (presets with uploads): upload your files into the project, with progress, checks and a suggested goal once they are in.
- **Output** (presets with outputs): the produced files, previewed and downloadable.

The monitor works in light and dark and is compact on a phone. It is built from small components that update in place (`tools/swarm/web/js`, plain ES modules, no build step). Design notes: `tools/swarm/DESIGN.md`. Accessibility and the antislop gate report: `tools/swarm/ANTISLOP-REPORT.md`.

## Autonomy and escalation

By default (`"autonomy": "full"`) you are not asked for approvals. Agents decide inside their expertise and record choices. They stop for you only in these cases:

| Code | Case |
|---|---|
| E1 | Irreversible or production-affecting action: deploy, real-data migration, delete, force-push, publish |
| E2 | Something agents cannot get: credentials, API keys, accounts, paid services |
| E3 | Legal, security or privacy exposure the docs do not settle |
| E4 | A business fact that cannot be inferred and is costly to get wrong: pricing, money, contract terms |
| E5 | Three runs in a row on one item with no progress (raised by the scheduler) |
| E6 | The credit budget is reached (the scheduler pauses) |
| E7 | The environment is broken: toolchain, Docker, database, network |
| E8 | Mockup review: every finished mockup batch waits for you before the item leaves the mockup stage, in any autonomy mode (`"mockupReview": false` turns it off) |
| E9 | `software-engineering-fde` only: discovery questions. Fewer than three core facts about a goal are known, so the PO asks up to five questions, once per goal, each with a recommended answer. The reply goes to `swarm-po` |

An E8 card has **Open mockups** (the gallery in the Docs tab), **Approve**, and a box for the changes you want; the button becomes **Request changes** when you type. An E8 reply goes to `swarm-po`, which releases the item to the next stage or sends it back to `swarm-ux`.

Reply in the card under **Needs you** on the Board. Your reply is written to the item's handoff log and `swarm-master` carries it out (deploy, migration, environment fix, applying a credential), then `swarm-po` continues the item. Set `"autonomy": "gated"` to make every approval wait for you, which suits a first run. Full rules: `.agents/docs/autonomy.md`.

## Configuration

`swarm.config.json` in the repository root. Missing fields use these defaults.

| Field | Default | Meaning |
|---|---|---|
| `autonomy` | `full` | `full`: the PO approves for you. `gated`: every approval waits for you |
| `mockupReview` | `true` | Hold every finished mockup batch for your review (E8). `swarm-ux` must first write sourced design research; the scheduler returns a batch without it |
| `maxAttempts` | `3` | Runs without progress before an item escalates (E5) |
| `parallel` | `1` | Runs at once. Above 1, different items share one working tree and git operations can collide |
| `maxCredits` | `0` | Credit cap for the session. `0` means no cap. At the cap the swarm pauses (E6) |
| `pollSeconds` | `5` | How often the scheduler looks for work |
| `runTimeoutMinutes` | `45` | A single run is stopped after this long |
| `idleMinutes` | `8` | A run is ended when its agent has been silent this long with no tool running (a leftover background job can keep a finished run open). Negative turns it off |
| `projectsDir` | `~/sabit-hive-project` | Hive only. Where projects are created |
| `maxCreditsTotal` | `0` | Hive only. Credit cap across all projects. `0` means no cap |

The other fields are copied into each new project's own `swarm.config.json`, so a project can differ.

**Email.** The hive emails people when a project needs a decision (an escalation, or a pause with an E-code). Who gets it is managed in the monitor: the **Notifications** button in the header lists the addresses and lets you add, edit, switch off, test and remove them, and choose for each address **all projects** (the default, including new ones) or only the projects you tick. The list is stored in the shared Postgres (database `sabit_hive`, next to the projects' databases), with a saved copy so mail still goes out while the database is down. `SWARM_EMAIL_TO` is imported once, on the first start, and then ignored. The SMTP login stays in the environment: `SWARM_SMTP_HOST`, `SWARM_SMTP_PORT`, `SWARM_SMTP_USER`, `SWARM_SMTP_PASS`, `SWARM_SMTP_FROM`, `SWARM_SMTP_SECURITY` and `SWARM_PUBLIC_URL` (the link in the mail); put them in `~/.config/sabit-hive/env` for the service and restart. `cd tools/swarm && go run . --email-test` sends a sample to everyone who is on. Details: `.agents/docs/swarm.md`.

Environment variables: `SWARM_RUNNER` (`auto`, `agy`, or `kiro`), `SWARM_AGY_BIN` (path to `agy`), `SWARM_KIRO_BIN` (path to `kiro-cli`), `SWARM_TOKEN` (see below), `TELEGRAM_BOT_TOKEN`, and `TELEGRAM_ALLOWED_CHAT_IDS`.

## Telegram bot

The Telegram adapter (`tools/swarm/telegram.go`) runs in-process inside `make hive` (not standalone, and disabled under `make hive-monitor`). It uses long-polling against `api.telegram.org` and binds directly to `Manager` and each project's event `Hub`.

1. Copy `.env.example` to `.env` and set:
   - `TELEGRAM_BOT_TOKEN` from `@BotFather`
   - `TELEGRAM_ALLOWED_CHAT_IDS` (comma-separated chat IDs; Telegram supergroups use the `-100...` prefix)
2. For group chats, disable Group Privacy in `@BotFather` (`/setprivacy` → `Disable`) or make the bot a group admin so plain-text messages can create goals without `/goal`.
3. Start with `make hive`. Available commands: `/projects`, `/use`, `/newproject`, `/settopic`, `/topicinfo`, `/goal`, `/status`, `/reply`, `/retry`, `/pause`, `/resume`. Project deletion (`remove` / `purge`) is currently only in the web monitor.

## FigCraft integration

`swarm-ux` can connect to [FigCraft](https://github.com/storytold/figcraft) (`FigCraft.app` 0.20.0+ via `figcraft-cli mcp`) on both `agy` and `kiro-cli` to author designs live, save `docs/design/design.figcraft`, and export full-page `preview.png` renders into `docs/design/mockups/MK-###-slug/` (shown in `INDEX.md` and the monitor's **Docs → Mockup gallery**). On a server with no screen it runs headless (`figcraft-cli mcp --headless`): `make figcraft-setup` registers it per project with `docs/design/` as the only folder it can read or write. See [.agents/docs/figcraft.md](.agents/docs/figcraft.md) for setup and folder-root alignment.

## Headless browser

Agents that need to look at a page (`swarm-ux`, `swarm-frontend`, `swarm-qa`, `swarm-tech-writer`, and the migration's recorder, builder and parity checker) get a browser from the hive itself: an MCP server over stdio (`tools/browser-mcp`) that uses a Chromium already on the host, so it does not depend on `playwright install`. Run `make browser-setup` once; the hive registers it for both `kiro` (`<project>/.kiro/settings/mcp.json`) and `agy` (`<project>/.gemini/mcp_config.json` and `~/.gemini/antigravity/mcp_config.json`). It reaches only loopback and project files, and saves screenshots only into media folders. The **More** menu shows an amber dot when the check fails. See [.agents/docs/browser.md](.agents/docs/browser.md).

## Working with the backlog

A backlog item is `docs/backlog/BL-###-slug.md`, copied from `_template.md`. You normally never write one; the PO does. Its front matter drives everything:

- `stage`: `spec`, `mockup`, `api`, `build`, `verify`, `uat`, `userdocs`, `done`
- `owner`: the agent that acts next
- `status`: `ready`, `in-progress`, `blocked` (a question for the PO), `needs-review` (the PO approves), `escalated` (waits for you), `done`

Goals you submit land in `docs/backlog/goals/`. Agents ask each other questions in the item's **Questions** table and pass work on in its **Handoff log**. Artifacts go where the template always put them: `docs/requirements`, `docs/design/mockups`, `docs/api/openapi.yaml`, `backend/`, `frontend/`, `docs/user`.

## Safety, cost and access

- **Credits:** each run spends Antigravity quota. Set `maxCredits` before leaving it unattended.
- **Permissions:** agents run headless (`--dangerously-skip-permissions`), and tool access is controlled by `tools:` in `.agents/agents/*/agent.md` plus each agent's write-scope rules. Force-push, `reset --hard`, `rm -rf` and `sudo` are forbidden for all of them.
- **Network:** the monitor listens on loopback only. To open it to your network, set `SWARM_TOKEN` and pass `--addr 0.0.0.0:7777`; the server refuses a non-loopback address without a token. Put TLS in front of it. Open `/?token=...` once to set a cookie.
- **Writes:** every write request needs an `X-Swarm` header, and the Host header is checked. Agent output is shown as text only.
- **Data:** each project's event log is `~/sabit-hive-project/<name>/.swarm/events.jsonl` (git-ignored). Delete that `.swarm/` to clear the history; backlog items and decisions are not affected.

## Troubleshooting

| Symptom | Likely cause and fix |
|---|---|
| Nothing starts | `agy` / `kiro-cli` is not authenticated or not on `PATH`. Run `agy` (or `kiro-cli login`), and set `SWARM_AGY_BIN` / `SWARM_KIRO_BIN` in `.env` if needed |
| Kiro fails with `Mode 'swarm-*' not found` | Installed `kiro-cli` is older than 3.x (v3 agent format is unsupported on 2.x). Run `kiro-cli update` to upgrade to 3.x, or switch to `SWARM_RUNNER=agy` |
| An agent says it has no write/edit/shell tools | Check that `.agents/agents/<agent>/agent.md` lists `tools:` (`read_file`, `write_file`, `edit_file`, `run_command`) in its YAML frontmatter |
| Item escalated with E5 | Three runs changed nothing. Read the item's last handoff row and the feed, fix the cause, then reply in the card on the Board |
| "Goal ... was not planned" | The PO could not plan it. Check the feed, then **Retry** |
| QA reports `db-ddl-check` failed | The database is down. Run `make db-up migrate-up` |
| Port 7777 in use | Run the scheduler directly with another `--addr` |
| Monitor shows "Server unreachable" | The scheduler stopped. Restart `make hive`; items on disk are intact |

## Repository additions

```
.agents/agents/           the nine Antigravity agents (`agent.md`) and their prompts
.kiro/agents/             the nine Kiro agents (v3 JSON) and their prompts
.agents/docs/swarm.md     roles, lifecycle, protocol
.agents/docs/autonomy.md  who approves, escalation codes E1-E8
.agents/docs/presets.md   the preset format and every preset's pipelines, team and limits
presets/                  software-engineering, software-engineering-fde, thesis, legacy-migration, content-studio
.agents/workflows/05-user-docs.md   the post-UAT documentation workflow
docs/backlog/             template for a project's items (a project's own live in ~/sabit-hive-project/<name>)
docs/decisions/           decisions and assumptions the team made for you
docs/user/                end-user handbook, tutorials, FAQ, release notes
tools/swarm/              scheduler and monitor (Go, no dependencies), DESIGN.md, ANTISLOP-REPORT.md
scripts/trace-check.sh    traceability gate used by make verify
swarm.config.json
infra/postgres/           one shared PostgreSQL for every project
infra/nginx/              the monitor behind nginx with a login, and the upload location
scripts/db.sh             database access for make targets (shared or own compose db)
```

## Known limits

- The scheduler and monitor are tested against fake `agy` and `kiro-cli` runners, and initial real runs were observed. A full goal through every stage on real agents has not been run.
- The presets other than `software-engineering` were tested with their own tool tests (Word files, parity checks, live verification) and with fake runners. No goal has gone through their real agents end to end yet: start with a small one.
- The `.docx` preview approximates Word, and the thesis tools cannot open Word. Open a finished file in Word once and press Ctrl+A, then F9, before you submit it.
- `parallel` above 1 is untested.
- The monitor was checked in Chrome only, with automated accessibility tests (axe-core) and no screen-reader pass.
- Autonomy removes your approvals, not the checks: the PO reviews files and QA verifies independently. Read `docs/decisions/` for the assumptions the team made.

## Credits and licenses

- Sabit colors, fonts and radius come from sabitcommunity.org. Plus Jakarta Sans and Inter are bundled under the SIL Open Font License (`tools/swarm/web/fonts/`).
- The antislop skills in `.agents/skills/` are MIT licensed (`.agents/skills/ANTISLOP-LICENSE`).
- Add your own license for the rest.

---

## The application template (<PROJECT>)

A project template for a Go API and a SvelteKit web app, built spec-first and designed to be driven by an AI coding agent. Requirements, mockups, database design, diagrams and the API contract are written down before the code, and the agent follows fixed workflows to produce them.

Agents read [`AGENTS.md`](AGENTS.md). This file is the guide for people.

### What you get

| Area | Choice |
|---|---|
| Backend | Go, standard `net/http`, PostgreSQL, `pgx` + `sqlc`, `goose` migrations |
| Frontend | SvelteKit, Svelte 5 (runes), TypeScript, Tailwind CSS v4 |
| API contract | OpenAPI 3.1 in `docs/api/openapi.yaml`, rendered with Stoplight Elements, linted with Spectral |
| Database docs | Mermaid ERD, data dictionary, DDL snapshot generated from migrations |
| Diagrams | Mermaid: C4 context and container, sequence and state templates |
| UI quality | [antislop](https://github.com/miqdadbadjuber/anti-slop) skills vendored in `.agents/skills/` (MIT) |
| Auth (starter) | Username/password and Google sign-in, server-side sessions, single-tenant. See `docs/adr/0002-auth-model.md` and `REQ-001` |

### Prerequisites

- Go 1.24 or newer
- Node.js 22 and npm
- Docker (for local PostgreSQL)
- `make`, `git`, `python3` (used by `make docs-serve`)

### Start a project

1. Copy this folder, then rename the placeholders:
   ```bash
   make init NAME=myapp
   ```
   (Sabit Hive does this for you when you create a project.)
2. Install dependencies and tools, then start the database:
   ```bash
   make setup        # also creates .env from .env.example and enables git hooks
   make db-up
   make migrate-up
   ```
3. Run it:
   ```bash
   make dev          # API on :8080, web on :5173
   make docs-serve   # API reference on http://localhost:8081
   ```
4. Open your AI agent in this folder and tell it what you want to build. It reads `AGENTS.md` and starts with the design interview (see below).

`make help` lists every target.

### How work flows

```
mockup (only if a screen has no approved mockup)
   ↓
01-spec → 02-backend → 03-frontend → 04-verify
```

Each step is a file in `.agents/workflows/`. Ask the agent to "run the spec workflow" and so on, or let it pick the next step.

| Step | You get |
|---|---|
| `mockup` | `DESIGN.md` (visual direction) and approved HTML mockups `MK-###` in `docs/design/mockups/` |
| `01-spec` | A requirement `REQ-###` in `docs/requirements/` with acceptance criteria and mockup references |
| `02-backend` | ERD, migration, DDL snapshot, data dictionary, diagrams, OpenAPI changes, then Go code and tests |
| `03-frontend` | Svelte code built from the mockup and the generated API types, with tests |
| `04-verify` | `make verify` output, traceability check, screenshots, antislop report |

Backend and frontend can run in parallel once `openapi.yaml` is merged. The agent stops for your approval on requirements, mockups, and any hard-to-reverse decision.

#### First thing to do on a real project

`DESIGN.md` is empty on purpose (`STATUS: TEMPLATE`). Before any UI work the agent will ask you for the product, audience, three tone words, references and brand constraints, then write `DESIGN.md`. It will not choose a style for you. Give it any logo, colors or fonts you must keep.

Then decide about the starter auth requirement: keep `REQ-001` and `docs/design/mockups/_briefs/auth.md`, adapt them, or delete them.

### Repository layout

```
AGENTS.md                 router for agents: rules, commands, index
DESIGN.md                 visual direction (template until a project starts)
CONTEXT.md                project vocabulary
.agents/
  docs/                   topic docs: stack, architecture, backend, frontend, docs standards, workflow, extending
  workflows/              mockup, 01-spec, 02-backend, 03-frontend, 04-verify
  skills/                 antislop skills
backend/                  Go API: cmd/, internal/<module>/, db/migrations, db/queries
frontend/                 SvelteKit: routes/, lib/features/<name>, lib/shared, lib/api
docs/
  requirements/           REQ-###
  design/mockups/         MK-### and INDEX.md
  database/               erd.md, data-dictionary.md, schema.sql (generated)
  diagrams/               c4, sequence, state
  api/                    openapi.yaml, index.html (Stoplight Elements)
  adr/                    architecture decision records
scripts/  Makefile  docker-compose.yml  .env.example
```

### Commands

| Command | Does |
|---|---|
| `make setup` | Install Go and npm dependencies, goose, sqlc, golangci-lint, git hooks |
| `make dev` | Run API and web together |
| `make db-up` / `db-down` | Start or stop PostgreSQL |
| `make migrate-up` / `migrate-down` | Apply or roll back migrations |
| `make migrate-new NAME=add_orders` | Create a migration |
| `make gen` | Generate sqlc code and the TypeScript API types from `openapi.yaml` |
| `make db-ddl` | Dump the schema to `docs/database/schema.sql` |
| `make docs-lint` | Lint `openapi.yaml` with Spectral |
| `make docs-serve` | Serve the API reference at :8081 |
| `make mockups-index` | Rebuild `docs/design/mockups/INDEX.md` |
| `make skills-update` | Refresh the vendored antislop skills |
| `make prod-build` / `prod-migrate` / `prod-up` | Build a release, migrate, and start it under pm2 (see below) |
| `make verify` | Generated-code check, lint, tests, API lint, schema drift check |

### Rules the agent follows

The full list is in `AGENTS.md`. In short:

- No feature code without a requirement, and no screen without an approved mockup.
- `openapi.yaml` changes first, then code. The generated `schema.d.ts` is never edited by hand.
- Database changes only through migrations, with the ERD and data dictionary updated in the same change.
- Backend layers: handler → service → repository. Frontend layers: routes → features → shared.
- Nothing is invented. Unknowns are marked `TBD-critical`, `TBD-important` or `TBD-optional` and raised with you.
- "Done" means `make verify` output is shown, not claimed.

These are defaults. You can change any of them: tell the agent, and it will edit the rule and record an ADR when the change is hard to reverse. `.agents/docs/extending.md` lists what is already flexible and what the template does not cover yet (realtime, background jobs, uploads, i18n, multi-tenant, other databases).

### Configuration

Copy `.env.example` to `.env` (done by `make setup`). Only variable names are committed. The Google sign-in and first-admin variables are empty by default:

| Variable | Purpose |
|---|---|
| `GOOGLE_CLIENT_ID`, `GOOGLE_CLIENT_SECRET`, `GOOGLE_REDIRECT_URL` | Google sign-in. Left empty, the Google option stays off. |
| `ADMIN_USERNAME`, `ADMIN_PASSWORD` | Seeds the first admin at startup if that user does not exist. Remove the password after first start. |

The backend does not read the auth variables until `REQ-001` is implemented.

### Deploying to UAT or production

Local development is unchanged. UAT and production run the compiled API (and optionally the SvelteKit server) under pm2 from versioned folders in `dist/releases/`:

```bash
cp .env.prod.example .env.prod      # use .env.uat for UAT; both are git-ignored
# fill in DATABASE_URL, PM2_NAME, API_PORT, ...
make prod-build   ENV_FILE=.env.prod WITH_WEB=1
make prod-migrate ENV_FILE=.env.prod
make prod-up      ENV_FILE=.env.prod WITH_WEB=1
make prod-up      ENV_FILE=.env.prod WITH_WEB=1 TAG=<old>   # roll back, no rebuild
```

Needs `pm2` (`npm i -g pm2`) and `goose` on the host. Put a reverse proxy with TLS in front. Full guide, release order and limits: `.agents/docs/deployment.md`. The Docker files remain as an alternative that no `make` target uses.

### Viewing the API reference

`make docs-serve` serves `docs/api/` and renders `openapi.yaml` with Stoplight Elements. The page loads the Elements script from unpkg, so it needs internet access.

### Changing the template

- Different CSS, database, router or tenancy model: see `.agents/docs/extending.md` and `docs/adr/`.
- Update antislop: `make skills-update`, then review the diff.
- Keep `AGENTS.md` short. Put detail in `.agents/docs/`.

### Known gaps

- The Go code passes `go vet` and `go test` (run in a Go 1.24 container) and the production container was run end to end with a bundled database. The dev flow (`make setup`, host-run migrations, `golangci-lint`, a full `make verify`) has not been run. Run `make setup && make db-up && make migrate-up && make verify` once and fix anything that fails.
- Go library choices for auth (argon2id, OIDC client, rate limiter) are not made yet.

### Licenses

The antislop skills in `.agents/skills/` are MIT licensed (`.agents/skills/ANTISLOP-LICENSE`). Add your own license for the rest.

