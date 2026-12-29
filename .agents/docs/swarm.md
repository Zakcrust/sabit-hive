# Sabit Hive (the agent swarm)

Ten agents (`.agents/agents/*/agent.md` for Antigravity `agy`, and `.kiro/agents/*.json` for Kiro `kiro-cli`), one per role, run by a small scheduler (`tools/swarm`) that also serves a web monitor and an optional Telegram bot. The scheduler is plain Go with no model calls: it reads the backlog, starts the agent that owns the next step as its own `agy -p` or `kiro-cli chat` process (configured via `SWARM_RUNNER=auto|agy|kiro` or `--runner`), and records everything that happens. The user gives goals and answers urgent escalations (via web monitor or Telegram). Nothing else needs them. See `autonomy.md`.

## Projects

The scheduler runs many projects, each in `<projectsDir>/<name>` with its own backlog, scheduler, events and ports. Everything below happens per project. See `projects.md`.

## Roles

| Agent | Owns (writes only here) | Workflow |
|---|---|---|
| `swarm-po` | `docs/backlog/**`, `docs/decisions/**`, `CONTEXT.md`. Approves stages for the user: may flip the `status` line of a REQ, ADR or mockup `notes.md` it reviewed. Writes no code. | `workflow.md`, `autonomy.md` |
| `swarm-ba` | `docs/requirements/**`, `CONTEXT.md` | `01-spec` |
| `swarm-ux` | `DESIGN.md`, `docs/design/**`, `frontend/src/lib/shared/ui/tokens.css` | `mockup` |
| `swarm-architect` | `docs/api/**`, `docs/database/**`, `docs/diagrams/**`, `docs/adr/**`, `backend/db/migrations/**` | `02-backend` steps 1-6 |
| `swarm-backend` | `backend/**` except migrations | `02-backend` steps 7-11 |
| `swarm-frontend` | `frontend/**` except `schema.d.ts` | `03-frontend` |
| `swarm-critic` | `docs/design/mockups/*/critique.md`. Audits each mockup batch it did not draw: PASS/FAIL per section, citing selectors. Edits no mockup. | `mockup` (critique) |
| `swarm-qa` | `docs/backlog/reports/**`, test files. Never fixes product code. | `04-verify` |
| `swarm-tech-writer` | `docs/user/**` | `05-user-docs` |
| `swarm-master` | Full shell and file access, used only for what the user's newest reply authorises. Runs only when the newest handoff row is the user's reply (an item handed to it by another agent goes to `swarm-po`, which escalates for a yes). A destructive step (force-push, `rm -rf`, dropping data, `sudo`) needs the reply to name it. Writes no product code unless the reply says to. | `autonomy.md` |

Every agent also edits its own backlog item. Writes outside the table are denied by the agent's permission rules.

## Backlog item lifecycle

`docs/backlog/BL-###-slug.md` (from `_template.md`) is the only channel between agents. Three fields drive the scheduler:

- `stage`: `spec` → `mockup` → `api` → `build` → `verify` → `uat` → `userdocs` → `done`
- `owner`: the agent that acts next
- `status`: `ready` (owner acts), `in-progress`, `blocked` (open question, PO routes it), `needs-review` (PO approves for the user), `escalated` (waits for the user), `done`

```
spec ─ba─▶ review ─po─▶ mockup ─ux─▶ review ─po─▶ api ─architect─▶ build ─backend─▶ ─frontend─▶
verify ─qa─▶ uat review ─po─▶ userdocs ─tech-writer─▶ review ─po─▶ done
```

`mockup` is skipped when the REQ waives mockups. `verify` failing sends the item back to the stage that owns the cause.

## Goal modes

These are the pipelines of the `software-engineering` preset (`presets/software-engineering/preset.json`; see `presets.md`). A goal has a `mode` (front matter of `docs/backlog/goals/GOAL-*.md`). Pick it in the **New goal** dialog, or in Telegram with `/goal patch <text>` or `/goal spec <text>` (plain text is `spec`). A goal without a mode is `spec`.

| Mode | Use for | What happens |
|---|---|---|
| `spec` (default) | Features and anything that changes a contract | `swarm-po` plans items that run the full lifecycle above. |
| `patch` | A bug fix or small tweak, such as moving a button | The scheduler writes one item (`kind: patch`, size S, stage `build`) with no agent run. It goes `build` ─developer─▶ `verify` ─qa─▶ `done`. |

Patch rules:
- The developer is `swarm-frontend` unless the goal text mentions more backend words (api, endpoint, sql, migration...) than frontend words; `swarm-backend` then.
- No REQ, mockup, ADR, UAT or user docs. The item cites the existing REQ, `MK-###` and `operationId` it touches. A bug fix still gets a failing test first, and a UI change still runs the antislop gates.
- `swarm-qa` still runs `make verify STRICT=1` itself and closes the item. There is no PO approval step.
- A patch must not change `openapi.yaml`, add a migration, change auth, or add a screen or endpoint. If it needs to, the developer sets `status: blocked` with a question starting `needs spec mode:`, and the PO promotes the item to `kind: spec` at stage `spec` for `swarm-ba`.
- `validate.go` accepts only the stages `build`, `verify`, `done` for a patch item. The monitor shows a `patch` tag and a three-step track.

## What the scheduler does each tick

1. `ready` or `in-progress`: start the `owner` agent.
2. `blocked`: start `swarm-po` to answer or route the open questions.
3. `needs-review`: start `swarm-po` to approve or reject. (In `gated` mode: escalate instead.)
4. `escalated`: wait. It stays until the user replies in the monitor. The reply goes to `swarm-master` (owner), which runs in `execute` mode, carries out the reply, and hands the item to `swarm-po`.
5. After each run it compares the item with its state before. New handoff rows, questions and answers become interaction events. Three runs in a row with no change or a failure escalate as E5.
6. A new `spec` goal (from the monitor) is planned by `swarm-po` into backlog items. A `patch` goal becomes one item directly, without a run.

Settings are in `swarm.config.json`: `maxGateBounces` (default 4), `maxQuestionHops` (default 3), `resumeSessions` (default off), `commandGates` (default on; false skips `cmd:` gate checks), `autonomy` (`full` or `gated`), `maxAttempts`, `parallel`, `maxCredits` (0 = no cap; the swarm pauses with E6 when reached), `maxCreditsPerDay`, `maxRunsPerStage`, `pollSeconds`, `runTimeoutMinutes`.

## Stage gates (checks in code)

A preset can list `gates`: checks the scheduler runs in Go, with no model call, when an item reaches a `stage` with a `status` (and optionally an `owner`). Checks run in order and the first that fails decides: the item goes back to `returnTo` (`@sender` is whoever wrote the newest handoff row) with a `swarm-scheduler` handoff row listing every finding, and the next run's task says why. A pass is remembered until the item file changes. After `maxGateBounces` failures in a row at one stage the item escalates as E5. The monitor shows each result as a `gate` event, and the status panel counts decisions made in code against agent runs.

The software-engineering preset has two:

| Where | Checks | On failure |
|---|---|---|
| `mockup`, `needs-review` | `html-craft`, `viewports`, `copy-inventory`, `variants`, `critique@swarm-critic`, `critique-fixes` | back to `swarm-ux`; a missing critique goes to `swarm-critic` |
| `verify`, `ready`, owner `swarm-qa` | `cmd:make verify` | back to the developer, before QA spends a run; full output in `.swarm/gates/` |

- `html-craft`: in each mockup of the batch (the MK ids in the newest handoff row), no Inter unless `DESIGN.md` names it, no font or `:root` hex color that `DESIGN.md` does not declare, no empty `icon`/`avatar`/`placeholder` element, no emoji icons, no `#10B981` with `#F5F5F5`, no nested bordered `.panel > .card`.
- `viewports`: `screenshots/360.png`, `768.png`, `1280.png`. The scheduler renders missing ones itself with headless Chromium (`make browser-setup`, or `SWARM_CHROME_BIN`).
- `copy-inventory`: `notes.md` has a copy inventory table and a Delivery Gate report.
- `variants`: while `docs/design/design-system.md` does not exist, the batch offers at least two `variants/*.html` whose layout fingerprints (layout declarations and structural element counts) differ, so a recolored copy fails. Variants present later must also differ.
- `critique` / `critique-fixes`: every mockup has a `critique.md` from `swarm-critic`, and every `FAIL:` line in it is answered under `## Critique fixes` in `notes.md` (matched by its keywords).
- `cmd:<command>`: runs without a shell in the project root and needs exit code 0. Shell syntax and destructive commands (`rm -r`, force push, `reset --hard`, `clean`, `sudo`, `drop table`) are refused when the preset loads. A `make` target in a project without a `Makefile` is skipped. `design-research` is also available as a check.

## Design system lock and taste memory

- When the user approves a batch (E8) and the item leaves the mockup stage, the scheduler copies the approved mockup's `:root` tokens and font links, plus the surface mode and style dials from `DESIGN.md`, into `docs/design/design-system.md`, once. Later batches reuse it exactly, skip variants, and write only the feature research note. Changing the direction needs a decision record and the user's yes; then delete the file.
- Every E8 reply that asks for changes is appended, in the user's words, to `docs/design/TASTE.md` under `## Learned feedback` (newest 30). `swarm-ux` and `swarm-critic` are told to read it.

## Run brief

Every agent run's task ends with facts the scheduler already has: the role's write scope (from its `.kiro/agents` definition), the artifacts the item links, whether the design system is locked and `TASTE.md` exists (design roles), the previous run's error, and a note when the last handoff row is a gate result. The task text is shown in full in the run's `run_start` event.

## Loops and sessions

- **Question hops** (`maxQuestionHops`, default 3, negative off): each time a `blocked` item is routed to `swarm-po` counts as one hop at that stage. One more `blocked` after the cap escalates as E5. The user's reply resets hops, gate bounces and stage runs.
- **Session resume** (`resumeSessions`, Kiro only, off by default): a role's next run on the same item and stage continues its previous session (`kiro-cli --resume-id`) instead of re-reading everything, for at most 4 runs, then starts fresh. A failed run, or a new stage, starts cold. The backlog item stays the only record.
- **Usage limit**: when the agent CLI says the account is out of quota (Kiro: `UsageLimitReachedError`, HTTP 402 `ServiceQuotaExceededException`), the run is not counted against its item and every project pauses with E6, which sends the paused email. Press Resume once the limit is lifted. A failed run reports the CLI's own error message when it gave one, and otherwise its stderr without log chatter (`[INFO]` lines, the Node.js SQLite warning).
- **Leftover processes**: at start-up the hive kills agent processes whose run tag belongs to a hive process that no longer exists.

## Checkpoint commits and media

- After every run that changed files, the scheduler commits the project's working tree itself (`autoCommit`, default on), so the agents' work is in git without anyone asking for it. The subject names the item, stage, agent, mode and run (`BL-025 build: frontend work (r0142)`); the body is the first line of the agent's final message. Author `Sabit Hive`. It uses `--no-verify`: checking is QA's job, a checkpoint must not be blocked by a lint hook. It never pushes. It skips while a merge, rebase or cherry-pick is in progress and reports a failure in the feed instead of failing the run. With `parallel` above 1 a checkpoint can hold another run's half-done edits; the next checkpoint completes them.
- Screenshots and other media stay out of git. The folders are the preset's `media` list (software-engineering: `docs/design/screenshots`, `docs/user/assets`, media under `docs/backlog/reports`; content-studio: `video/out` and report media), ignored by the template's `.gitignore`.
- `docs/media-index.md` is tracked and rewritten at every checkpoint: every media file, one path per line, grouped by folder. Agents find evidence with `grep BL-024 docs/media-index.md` or `ls`, which works even with search tools that skip git-ignored files. Every agent prompt says so.

## Budgets and models

- **Daily cap** (`maxCreditsPerDay`, default 1000, per project, 0 = off): once the runs that finished today (local date) spent that much, the project pauses with E6, which sends the email. It resumes by itself the next day. Pressing Resume lets it run for the rest of today. Today's total is rebuilt from `.swarm/events.jsonl` on restart. The header shows `today 123.4 of 1000 credits`.
- **Runs per stage** (`maxRunsPerStage`, default 15, 0 = off): an item escalates as E5 after that many runs at one stage, even if every run changed the file (the no-progress check only catches runs that change nothing). The user's reply resets the count.
- **Models** (Kiro runner only): the preset's `models` table picks `--model` per run. Both presets send routing (`route`), front-matter repair (`repair`) and goal planning (`goal`) to `claude-haiku-5.5` and everything else to `auto`, Kiro's default. When a cheap run fails or changes nothing, the next attempt on the same work uses the next tier up, so a weak model costs a retry, not a worse result. The Tasks list has a Model column. See `presets.md`.
- **Ponytail** (github.com/DietrichGebert/ponytail, MIT): `swarm-backend`, `swarm-frontend` and the content preset's `swarm-producer` carry its rules for writing the least code that works, as a section of their prompts. `AGENTS.md` wins where they differ (every acceptance criterion still gets its test). The vendored copy and licence are in `.agents/skills/ponytail/`.

## Monitor

The monitor is branded Sabit Hive. Identifiers keep the `swarm` name: agent ids, `tools/swarm/`, `swarm.config.json`, `.swarm/`.

```bash
make hive            # agents + monitor at http://127.0.0.1:7777 (+ Telegram bot if configured)
make hive-monitor    # monitor only, starts no agents and no Telegram bot
```

If `agy` or `kiro-cli` is not on `$PATH`, set `SWARM_AGY_BIN` or `SWARM_KIRO_BIN` in `.env` (and optionally `SWARM_RUNNER=auto|agy|kiro`, or `--runner`). Custom agent definitions in `.agents/agents/*/agent.md` (for `agy`) must declare `tools:` (`read_file`, `write_file`, `edit_file`, `run_command`) in YAML frontmatter, while `.kiro/agents/*.json` configures `kiro-cli`. For `swarm-ux` FigCraft MCP integration (`figcraft-cli` + `FigCraft.app`), see `figcraft.md`.

- **Status panel:** one sentence on where things stand and the button that acts on it, with progress and a stage strip that filters the board.
- **Team:** who is running what, and the last thing they said.
- **Activity:** three lists of the live event log. *Events* are messages (rendered as Markdown), handoffs, questions, answers, run starts and ends; *Tasks* is one row per run with agent, item, mode, status, time taken, tool count and credits; *Tool calls* is one row per call with its input and output. All three share a search box (every word must match, in any order), the agent, item and run filters, and a Newest or Oldest first button. In Tasks and Tool calls every column header sorts. A toast appears when a task starts while the page is open; the Toasts switch in the header mutes it.
- **Board:** the home view. Backlog items as cards in lanes by who acts next (Needs you, Working now, Up next, Done), with handoffs and questions in each card's history.
- **Interactions:** a map of who handed to, asked or answered whom, with the router in the middle, and the same facts as a searchable, sortable list. Click an agent (or focus it and press Enter) to narrow the list to it.
- **Decisions:** records in `docs/decisions/`, with assumptions flagged.
- **Production** (More menu, and a button in the status panel once every item is done): the hive-wide Cloudflare token, the domain and DNS plan, the `.env.prod` form, the launch steps with their streamed output, and a scan of what is running for the project or for all projects. Details in `deployment.md`.
- **Escalations:** a card in the **Needs you** lane with a reply box. **New goal** and **Pause** are in the header; project, notification and browser settings are under **More**.

Design direction and the antislop report are in `tools/swarm/DESIGN.md` and `tools/swarm/ANTISLOP-REPORT.md`.

Security: it listens on loopback only. To expose it, set `SWARM_TOKEN` and `--addr 0.0.0.0:7777` (the server refuses a non-loopback address without a token), and put TLS in front. Every write needs an `X-Swarm` header and the Host header is checked on loopback. Agent output is shown as text only. Events are stored in `.swarm/events.jsonl` (not committed).

## Telegram bot

The Telegram adapter (`tools/swarm/telegram.go`) runs in-process as a goroutine inside `make hive` (not standalone, and disabled under `make hive-monitor`). It uses `net/http` long-polling and connects directly to `Manager` and each project's event `Hub`.

Required `.env` variables:
- `TELEGRAM_BOT_TOKEN`: bot token from `@BotFather`.
- `TELEGRAM_ALLOWED_CHAT_IDS`: comma-separated allowed chat IDs (required for safety; supergroups use the `-100...` prefix).

For groups, disable Group Privacy in `@BotFather` (`/setprivacy` → `Disable`) or make the bot an admin so plain-text messages can create goals without `/goal`. Commands: `/projects`, `/use`, `/newproject`, `/settopic`, `/topicinfo`, `/goal`, `/status`, `/reply`, `/retry`, `/pause`, `/resume`. Project deletion is currently available only in the web monitor (`Manager.Delete`).

## Email notifications

The hive emails you when a project needs a decision: an item goes `escalated` (E1-E5, E8, and an unplannable goal), or a project pauses with an E-code (E6 credit cap, E7 failed setup). Nothing else is mailed.

**Who gets it is managed in the monitor.** The **Notifications** button in the header opens the list: add an address, give it a name, switch it on or off, send it a test, edit it, remove it. Each address hears about **all projects** (the default, including projects created later) or **only the projects you tick**; a purged project drops out of every choice. Every address gets a message of its own, so nobody sees the others. Changes apply to the next event, with no restart. The list shows when each address was last mailed and the error if the last send failed.

**Where it is stored.** In the shared Sabit Hive Postgres (the `sabit-hive-postgres` container), in its own database `sabit_hive` (`SWARM_NOTIFY_DB` overrides the name), tables `notify_subscribers`, `notify_subscriber_projects` and `hive_meta`. The hive reaches it with `docker exec ... psql -U hive`, like it does for project databases, and passes every value as a psql variable, never in the SQL text. A project named `sabit-hive` is refused, because its database would collide. Because "the database is down" is something you want an email about, every successful read is also saved to `~/.config/sabit-hive/subscribers.json` (mode 0600), the notifier reads an in-memory copy, and the copy is refreshed every 30 seconds. While the database is unreachable, mail keeps going to the last known list and the dialog says so and refuses changes until the database is back (**Check database** retries at once). If the hive starts with neither the database nor a saved copy, it uses `SWARM_EMAIL_TO`.

**First start.** `SWARM_EMAIL_TO` (comma-separated) is imported into the database once, the first time the database is set up. After that the variable is ignored; manage the list in the monitor. The import is recorded, so removing every address does not bring the old ones back.

**SMTP stays in the environment**, because it holds a password: `SWARM_SMTP_HOST`, `SWARM_SMTP_PORT`, `SWARM_SMTP_USER`, `SWARM_SMTP_PASS`, `SWARM_SMTP_FROM`, `SWARM_SMTP_SECURITY` (`starttls`, `tls` or `none`; default follows the port: 587 STARTTLS, 465 TLS, 25 none) and `SWARM_PUBLIC_URL` (the monitor link in the mail). For the background service, put them in `~/.config/sabit-hive/env`. Without host and from, mail is not sent (the list can still be edited, and the dialog says why nothing goes out); a half configuration is logged and ignored.

- **Test:** the **Send test** button sends a sample escalation to that one address. `cd tools/swarm && go run . --email-test` sends it to every address that is turned on.
- **STARTTLS is never optional.** With `starttls` the send fails if the server does not offer it. `none` sends in plaintext and credentials with it only to localhost.
- **Duplicates:** the same project, item, reason and address is sent once per 15 minutes, so an address added later still gets the next event. A failed send is retried twice, recorded on the address, logged (`email: not sent to ...`) and tried again on the next identical event.
- **Templates:** `tools/swarm/emailtmpl/` holds `escalation` and `paused`, each as `.subject.tmpl`, `.txt.tmpl` and `.html.tmpl`. Every mail has a text and an HTML part. Set `SWARM_EMAIL_TEMPLATES_DIR` to a folder and any file with the same name there replaces the built-in one; a template that fails to parse is an error, not a silent fallback. Fields: `Subject Kind Project Item Title Stage Pipeline Owner Code Summary Reason LastHandoff Link Time`. The HTML template escapes agent text.

## Handoff protocol

1. Start: read the backlog item, its last handoff row, and the artifacts it links. Nothing else is guaranteed to be in context.
2. Work inside your table row.
3. Finish: append one handoff row, link artifacts, set `stage`, `owner`, `status`.
4. Need another role: add a `Questions` row, set `status: blocked`, stop.
5. Need the user (E1-E7 only): `status: escalated` with the reason code.

## Verification

- `swarm-qa` runs `make verify STRICT=1` itself. A developer's pasted output is not accepted.
- `make trace-check` fails when a requirement is not linked to its mockups, `operationId`s and tests. Each link is checked once the work that makes it is done: mockups from stage `api`, operations from `build`, tests from `verify`, taken from the furthest backlog item whose `req:` names the requirement. So an approved requirement for an item still in spec or build does not fail QA's gate on another item, and nobody needs to set it back to `draft`. An `implemented` requirement, or one no item names, gets every check. A `NOTE` line lists the requirements with checks still waiting.
- `make backlog` lists items. `make hive-test` tests the scheduler against fake `agy` and `kiro-cli` runners and uses no credits.

## Limits

- Runs are sequential by default (`parallel: 1`). With `parallel > 1` different items run at once in the same working tree; concurrent git operations can collide, so use it only for items that touch different areas.
- Agents have no memory between runs unless `resumeSessions` is on, and then only within one stage. The backlog item is the memory.
- Each run spends credits. Set `maxCredits` for unattended runs.
- Autonomy removes the user's approvals, not the checks: the PO reviews the artifacts and QA verifies independently. Review `docs/decisions/` for assumptions the team made.

## Document checks
Every scheduler tick validates `docs/backlog/BL-*.md` and `docs/decisions/DEC-*.md`.
- A backlog file needs a closed `---` front matter block with `id` (starts with the file's `BL-###`), `stage` (one of the eight), `status` (`ready`, `in-progress`, `blocked`, `needs-review`, `escalated`, `done`) and `owner` (unless done); `escalated` needs `escalation`. A decision needs `id`, `title`, `by`, `date`.
- An invalid file is never routed. The monitor shows it as an alert with the reasons, and `swarm-po` gets a `repair` run limited to the front matter, at most twice per file. After that the alert stays until someone fixes the file.
- Attachments to an item (for example `BL-008-frontend-report.md`) are backlog files too: give them `id: BL-###-report`, `stage: done`, `owner: swarm-po`, `status: done`.

## Design research and mockup review
- `swarm-ux` writes `docs/design/research/design-research.md` before any mockup (`.agents/workflows/design-research.md`): product direction, audience, brand, references, taste and feel, theme options, decision, principles, assumptions. It uses `web_search` and `web_fetch` and cites sources.
- When a mockup batch reaches `status: needs-review` at stage `mockup`, the scheduler first checks that file for every required section, at least 3000 characters, and at least one URL. If it fails, the item goes back to `swarm-ux` with a handoff row saying what is missing.
- If it passes, the scheduler escalates the batch as E8 in every autonomy mode (`mockupReview`, default true). The reply goes to `swarm-po`: approval flips the mockups to approved and advances the stage; changes go to `swarm-ux` in the handoff row. No `api` or `build` work starts before then.

## Dependencies
`blocked_by: [BL-###]` is enforced from the `mockup` stage on: the item waits until each blocker is `done` or has left the `mockup` stage (its mockups were approved). Spec work is never held, and a blocker that does not exist holds nothing back.
