---
id: REQ-002
title: Git manager tab per project in the hive monitor
status: implemented
owner: TBD-optional
---

> Scope: the Sabit Hive monitor (`tools/swarm`), not a generated project. Applies to each project's repository in `<projectsDir>/<name>`. The hive repo itself and repos outside `projectsDir` are out of scope.

## User story
As the hive operator, I want a Git tab in each project of the monitor, so that I can see the state of its repository, read its history, set its remote and give it a GitHub token without a terminal.

## Acceptance criteria
- **AC-1** Given a project, when I open its Git tab, then I see the current branch, clean or dirty (counts of staged, modified, untracked files), ahead/behind of the upstream, last commit (hash, author, date, subject) and the `origin` URL (credentials stripped).
- **AC-2** Given the Projects list, when I open the monitor, then each project shows a one-line git status (branch, dirty marker, ahead/behind) from the same scan, and a project whose folder is not a git repository is flagged.
- **AC-3** Given a repository, when I open Commits, then I see a paginated log (50 per page) and can open one commit to read its message and changed-file list with its diff.
- **AC-4** Given a repository, when I open Branches, then I see local and remote branches, which one is checked out, and each one's last commit.
- **AC-5** Given a dirty tree, when I open Changes, then I see changed files with status and can read the working-tree diff of one file. Files over 1 MB or binary show "not shown" with the size.
- **AC-6** Given a repository, when I browse Files, then I can open a tracked file at HEAD (read only, same size and binary limits). Paths that resolve outside the repository are rejected (400).
- **AC-7** Given a valid `https://` or `ssh` remote URL, when I save it as `origin`, then `origin` is added or changed. An invalid URL is rejected with a field error and nothing changes.
- **AC-8** Given a remote URL that contains credentials, when I save it, then it is rejected: the token is stored separately (AC-9).
- **AC-9** Given I paste a GitHub token, when I save it, then it is stored for this project only, and no other project can use it.
- **AC-10** Given a stored token, when the UI or API returns project data, then the token value is never included. The UI shows only "set" and its last 4 characters, plus Replace and Remove.
- **AC-11** Given a stored token, when I press Test, then the hive calls the GitHub API read-only (`GET /user`, and `GET /repos/{owner}/{repo}` when `origin` is a GitHub URL) and shows valid or invalid, the account login, the token expiry if GitHub reports it, and whether the repo is reachable. No create, push or write call is made.
- **AC-12** Given a stored token and a GitHub `origin`, when I press Refresh remote, then the hive runs `git fetch origin` using the token (never written to `.git/config`, never in a process argument or log) and the ahead/behind updates. Without a token, fetch uses the system git credentials.
- **AC-13** Given any Git tab action, when the project's scheduler is running, then read actions still work, and the working tree, index and branches are never modified. Only `origin` config, the token and remote-tracking refs (fetch) change.
- **AC-14** Given a git command fails or times out (15 s), when the tab loads, then that panel shows the error with the command's stderr (token redacted) and the other panels still load.
- **AC-15** Given the token appears in git output, feed, run logs or API errors, then it is replaced with `***`.

## Mockups
- MK-### Git tab: status header, Commits, Branches, Changes, Files, Remote and token. TBD-critical (see `_briefs/git-manager.md`).
- States: loading, not a repository, no remote, no token, token invalid, fetch failed, empty history, large or binary file.

## API (names only; shapes defined in 02-backend)
`getProjectGitStatus`, `listProjectCommits`, `getProjectCommit`, `listProjectBranches`, `listProjectChanges`, `getProjectChangeDiff`, `getProjectGitFile`, `setProjectGitRemote`, `setProjectGitToken`, `deleteProjectGitToken`, `testProjectGitToken`, `fetchProjectGitRemote`.
Routes sit under `/api/projects/{p}/git/...` in the swarm server. The contract for them lives in `docs/api/openapi.yaml` (a swarm section, or a separate `docs/api/swarm.yaml`: see open questions).

## Data
No database. Token storage per project (see open questions). `origin` lives in the repo's own `.git/config`. Variable names go in `.env.example` and `.env.prod.example`.

## Non-functional
- Security: token write-only over the API, file mode 0600, never in `.git/config`, process args, logs, events or the feed. Git runs with `GIT_TERMINAL_PROMPT=0` and a fixed argument list (no shell). Ref names, paths and SHAs are validated before use. The monitor listens on loopback only; keep it so.
- Performance: status in under 1 s on a repo of 10k commits; the Projects list scans in parallel with a 3 s per-repo cap.
- Accessibility and copy: antislop + antislop-extended-ux gates apply.

## Decisions (user waived the review; defaults taken)
- Token lives in `~/.config/sabit-hive/git-tokens/<project>` (`$XDG_CONFIG_HOME` honoured), mode 0600, outside the project folder. It is deleted on Purge. No env var, so `.env.example` is unchanged.
- Refresh remote (`git fetch origin`, no prune, no tags) is an explicit button. The token reaches git through a one-shot `GIT_ASKPASS` helper (works on git 2.25) and is never in an argument or `.git/config`.
- GitHub only (`https://github.com/o/r` or `git@github.com:o/r.git`). Mockup waived: the tab reuses the monitor's existing patterns (tabs, lists, output panel).
- API contract: `docs/api/swarm.yaml`.
