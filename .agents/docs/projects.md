# Projects

Sabit Hive runs many projects from one monitor. Each project is its own copy of its preset's template (see `presets.md`; the default preset is `software-engineering`, the application template described here) in `<projectsDir>/<name>` (default `~/sabit-hive-project/<name>`, outside the repository, so updating or rebuilding the hive and its background service never touches your projects). Goals, backlog, decisions, agents' runs, events, credits and git history are per project. Nothing is shared except the agent definitions and one Postgres server.

## Create one

Monitor header, **New project**, then a name (3-32 characters: lowercase letters, digits, hyphens, starting with a letter). The scheduler:

1. Picks the preset (default `software-engineering`) and copies its template (not `tools/`, `infra/`, the hive's own backlog, decisions or `.env` files), renaming `<PROJECT>` and `example.com/app` to the name.
2. Links `.kiro/agents` to the hive's agent definitions, so every project always runs the current agents. The link and `swarm.project.json` are git-ignored in the project.
3. Picks a free backend port (from 8100) and web port (from 5200) and writes them to the project's `.env` as `PORT` and `WEB_PORT`.
4. Writes `.env` with a database name, role and random password for the shared Postgres.
5. Runs `git init` and a first commit.
6. Pauses the project and runs `make setup` then `make db-up` in it. When both pass it resumes. If one fails, the project stays paused with a **Retry setup** button and the output in the feed.

The hive creates the directory when it starts. Change the location with `projectsDir` in `swarm.config.json`: `~` is your home directory, an absolute path is used as given, and any other relative path is relative to the Sabit Hive repository.

## Shared Postgres

One container, `sabit-hive-postgres`, defined in `infra/postgres/docker-compose.yml`. Its admin password and host port (first free from 5433) are in `infra/postgres/.env`, written when the first project is created. Each project gets a database and a role named after it (hyphens become underscores). Other projects' roles cannot connect to it.

In a project, `SHARED_DB=1` in `.env` makes `make db-up`, `db-down`, `db-ddl` and the `make verify` database check use the shared server through `scripts/db.sh`. `make db-down` leaves it running because other projects use it. Without `SHARED_DB`, a project uses its own compose `db` service as before.

## Remove or purge

Monitor header, **Manage**, then pick one and type the project name to confirm. Both stop the project's scheduler and kill its running agents and setup first.

- **Remove:** takes the project off the monitor. The folder and the database stay. The scheduler renames `swarm.project.json` to `swarm.project.json.removed`, so the project is not loaded again. To bring it back, rename the file and restart the hive.
- **Purge:** drops the project's database and role in the shared Postgres, then deletes the folder, including its git history. This cannot be undone. If the shared database is stopped, the purge is refused and nothing changes: start it with `make db-up` in any project, or use Remove.

The scheduler refuses to delete a folder that is not `<projectsDir>/<name>` holding a `swarm.project.json`. Deleting a project's `.kiro/agents` link never touches the hive's agents. Dev servers or pm2 processes you started yourself (`make dev`, `make prod-up`) are not stopped.

## Git tab

Each project has a **Git** tab (REQ-002, `docs/api/swarm.yaml`). It reads the project's repository (branch, dirty counts, ahead/behind, commits with diffs, branches, working-tree changes, tracked files at HEAD) and never changes the working tree, the index or a branch. The project switcher shows `branch *` (dirty) and `↑ahead ↓behind` next to each name.

- **Remote:** sets `origin`. Only `github.com` addresses without credentials are accepted.
- **Token:** one GitHub token per project, write-only. It is stored in `~/.config/sabit-hive/git-tokens/<project>` (mode 0600), outside the project folder, and deleted on Purge. **Test** makes read-only GitHub calls (`/user`, `/repos/{owner}/{repo}`). A fine-grained token with read-only Contents and Metadata is enough.
- **Refresh remote:** `git fetch origin` with the token, on request only. It adds remote-tracking refs and removes nothing.
- The token is not used by agents: pushing from a project still needs your own git credentials.

## Running a project's app

Run `make dev` inside `~/sabit-hive-project/<name>`. The API listens on `PORT` and the web app on `WEB_PORT`, so projects can run side by side. The ports are listed in the project's `README.md` and `swarm.project.json`.

## Sessions

- Every project has its own scheduler, `parallel` and `maxCredits` (its own `swarm.config.json`), and runs at the same time as the others.
- The URL carries the project (`/?project=name`). Open two tabs to watch two projects.
- `maxCreditsTotal` in the hive's `swarm.config.json` caps credits across all projects (0 = no cap). At the cap every project pauses (E6).
- An escalation in a project you are not viewing appears as an alert in the current one, and the switcher marks the project.

## Limits

- A project does not update when the template changes. Template fixes are copied by hand.
- The Makefile's `hive` targets are copied into projects but do nothing useful there. Run the hive from the Sabit Hive repo.
