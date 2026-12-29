# Brief: Git tab per project (for REQ-002)

Content and state brief, no visual design. Use in the `mockup` workflow after `DESIGN.md` direction is known for the monitor.

## Screens
| Proposed ID | Screen | Purpose | Primary action |
|---|---|---|---|
| MK-### | Git tab, overview | Branch, dirty counts, ahead/behind, last commit, origin | Refresh remote |
| MK-### | Commits and commit detail | Read history and one commit's diff | Open commit |
| MK-### | Branches | Local and remote branches, checked-out one | none (read only) |
| MK-### | Changes and Files | Working-tree diff, tracked file at HEAD | Open file |
| MK-### | Remote and token | Set origin, add, replace, remove and test the token | Save, Test |
| MK-### | Projects list row | One-line git status per project | Open tab |

## Fields and rules (from REQ-002)
- Origin: `https://github.com/<owner>/<repo>(.git)` or `git@github.com:<owner>/<repo>.git`. No credentials in the URL.
- Token: write-only input, shown afterwards as "set, ends …abcd". Replace, Remove, Test. Explain the minimum scope (read-only Contents + Metadata) in one line.

## States
Loading, not a repository, no remote, no token, token valid (login, expiry), token invalid, fetch failed (stderr), empty history, binary or over-1 MB file, git timeout. Panels fail independently.

## Accessibility notes
Diffs are readable without color alone (+/- markers), tab list is keyboard operable, token field is a password input with a show toggle, test and fetch results are announced.

## Out of scope
Commit, stage, checkout, merge, push, create repo, open PR, other git hosts.
