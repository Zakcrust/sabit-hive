# Workflow 05: user docs (post-UAT)

**Goal:** documentation for people who use the application, written from what UAT confirmed. Runs after UAT is signed off for a backlog item (by `swarm-po` for the user under autonomy, or by the user). Owner: `swarm-tech-writer`.
**Read:** `CONTEXT.md`, `DESIGN.md` (tone), `docs-standards.md`. **Load skills:** `antislop`, `antislop-copywriting`, `antislop-extended-ux`.
**Output:** `docs/user/`. Never edit code, specs, or mockups. A gap found there becomes a bug or a question, never a silent fix.

## Preconditions
- Backlog item `stage: userdocs`, set by the PO after UAT sign-off. The sign-off is recorded in the item's handoff log.
- Every REQ in the item has `status: implemented`.
- A running UAT build, or screenshots of one, is available. If neither is, add a `Questions` row for `swarm-po`, set `status: blocked`. Do not describe screens from mockups alone.

## Layout
```
docs/user/
  README.md              language, audience, app version covered, page index
  handbook/<topic>.md    reference: what each screen and setting does, by role
  tutorials/<task>.md    task walkthroughs, start to finish, one goal each
  faq.md                 questions users actually hit; each links to its page
  release-notes/<version>.md   what changed for users, from implemented REQs
  assets/                screenshots named <page>-<step>-<width>.png
  _templates/            handbook-page.md, tutorial.md
```
Every page starts with front matter: `reqs: [REQ-###]`, `mockups: [MK-###]`, `app_version`, `audience`, `verified: YYYY-MM-DD`.

## Steps
1. **Scope.** Read the backlog item, each REQ (user story and ACs), mockup `notes.md`, and `CONTEXT.md`. List the user tasks the feature supports. One task, one tutorial.
2. **Language and audience.** If `docs/user/README.md` does not state them, take them from the product-direction record in `docs/decisions/` and write them in the README. Use the product's vocabulary from `CONTEXT.md` exactly. No internal IDs (`REQ-###`, `BL-###`) in the body text, only in front matter.
3. **Walk the app.** Run each task end to end on the UAT build. Record the real labels, order, and results. Get screenshots with `make doc-shots ITEM=BL-###` (1280 px and 360 px, from the item's screenshot specs, written to `docs/user/assets/`). Read the exact labels and messages with `make doc-text URL=http://localhost:<WEB_PORT>/<path>` (text, or `FORMAT=markdown` for links). Do not start servers or write capture scripts. Never invent a button, field, or message.
4. **Compare.** Each AC must match what the app does. A mismatch is a defect: add a `Questions` row to the backlog item addressed to `swarm-po` with the observed and expected behavior, and do not document the unverified behavior.
5. **Write.** Tutorials from `_templates/tutorial.md`: goal, prerequisites, numbered steps (one action each, the exact label in bold, the visible result), what to do when it fails. Handbook pages from `_templates/handbook-page.md`: purpose, who can do it, fields and options, limits, related tasks. Plain language, second person, present tense, no filler, no marketing. Warnings only where data loss or an irreversible action is possible.
6. **Errors and edge cases.** For each error state in the mockup, document the message the user sees and the fix. Use the strings from the app.
7. **Release notes.** One entry per user-visible change, written as the user's benefit and what to do differently. Skip internal changes.
8. **Check.** Every step was run on the build. Every link resolves. Every screenshot is current. Every page has front matter. Run `make trace-check` (warns when an implemented REQ has no page).
9. **Handoff.** Set the item `stage: done`, `status: needs-review`, `owner: swarm-po`. Add the page list to Artifacts and what you could not verify to the handoff log.

## Done when
- [ ] Every implemented REQ in the item appears in some page's `reqs:`
- [ ] Each tutorial was run start to finish on the UAT build, `verified:` date set
- [ ] No behavior documented that the app does not show
- [ ] `antislop-copywriting` pass done; no restated headings or padded sections
- [ ] `make trace-check` shows no warning for these REQs
- [ ] Open questions are in the backlog item, not in the pages

## Staying current
When a later REQ changes a documented screen, the PO opens a `userdocs` item. The writer updates the affected pages and bumps `app_version` and `verified`. Pages that still describe removed behavior are deleted, not left with a note.
