# Sabit Hive: antislop report

Mode: during (session override). Direction: [DESIGN.md](DESIGN.md). Colors, fonts and radius are taken from sabitcommunity.org's own stylesheet; the name and the text wordmark were chosen with the owner (R-37, R-23). Design Read: internal operations console for the person who runs the hive, in Sabit's visual language, ENERGY 1 / RHYTHM 2 / MOTION 1. Screen mode for extended-ux: operate.

After the rebrand both runs were repeated and ended `RESULT: PASS` (static run: 3 widths, 2 themes, axe on every tab; live run: every write control). Evidence comes from two Playwright runs against real Chrome: `run.js` (static data, light and dark, 1280 / 768 / 360 px, axe-core, tap-target and overflow measurements, keyboard) and `live.js` (a running swarm with a fake `kiro-cli`, every write control). Both ended `RESULT: PASS`. The scripts are not in the repo.

## Block 1: Hard Gate

| Rule | Result | Evidence |
|---|---|---|
| R-02 em dash | PASS | `grep` for the character over `web/` and `DESIGN.md` finds none. The fallback `short()` that returned one now returns an empty string. |
| R-03 mobile | PASS | No horizontal overflow at 1280, 768, 360 in light and dark (measured `scrollWidth - innerWidth = 0` on every tab). At 360 every button, select, input, tab and summary is at least 44 px tall. The three layout states are wide (sidebar 280), middle (220) and narrow (single column, agent grid). |
| R-17 / R-18 / R-36 / R-38 | PASS | No statistics, people, testimonials or claims in the shipped UI. Demo data used for the screenshots lives in `/tmp` only. Credits and counts come from the API. |
| R-23 assets | PASS | No logo, avatar or imagery. The wordmark is text in Sabit's heading font, as agreed. Fonts are Sabit's own, downloaded with permission. |
| R-24 / R-26 navigation and controls | PASS | Four tabs, each switches a real panel. Every button was clicked: New goal, Cancel, Add goal, Escape, Pause, Resume, Send reply, Retry, agent cards, filters, Tool calls, Follow, item and event details. Each did what its label says. |
| R-25 contrast | PASS | Computed with `contrast-check.py`. Light: text 16.2 to 17.1:1, muted 8.9 to 9.4, accent text `#0369a1` 5.6 to 5.9, attention `#8a5a00` on its tint 5.3, alarm 5.7 to 6.5, control edges 4.2 to 4.5 (3:1 needed). Dark: text 15.7 to 17.0, muted 9.6 to 10.4, accent 8.2 to 8.9, attention 7.8, alarm 9.1, edges 5.7 to 6.2. Header band on `#12014e`: white 18.4, soft text 10.8, stage bars 7.5, sky 8.3, amber 8.6, alarm tint 10.9. The site's own sky `#0284c7` is 3.9 to 4.1:1 on light, so it is used for marks only (dots, bars, focus) and the darker `#0369a1` for text. Dividers (1.3 to 1.5:1) carry no meaning. |
| R-27 states | PASS | Feed: loading, empty, filtered-empty, load-failed. Items, interactions, decisions and agents each have an empty line. Connection: Connecting, Reconnecting, Server unreachable. |
| R-28 FAQ | PASS | None. |
| R-32 keyboard | PASS | Tab order follows the page. Tabs work with arrow keys. Dialog closes on Escape. Fourteen consecutive Tab stops all showed a 3 px outline. Scrollable output blocks are focusable. |
| R-33 patching scripts | PASS | None. |
| R-34 themes | PASS | Light and dark both rendered and checked. Follows the system setting; there is no toggle. |
| R-35 verify | PASS | Both runs above. No console errors in either. The one earlier error (favicon 404) was fixed. |
| R-37 direction | PASS with a flag | Direction exists but was written by the assistant. Review `DESIGN.md`; changing it changes the UI. |
| R-39 semantics | PASS | `cursor: pointer` set once in the base layer, `not-allowed` on disabled. Controls are native `button`, `select`, `input` elements. Every control has a visible label (the escalation reply and the goal dialog included). Hover, active and disabled states differ by more than color. Motion is a 150 ms color change under `prefers-reduced-motion: no-preference`. `lang`, unique title, one `h1`, no skipped levels, no zoom block. Landmarks: `header`, `aside`, `main`. There is no site `nav` and no `footer` because there are no pages and no footer content; adding them would be filler. axe-core (WCAG 2.2 A/AA plus best practice): zero violations on all four tabs, light at three widths and dark at 1280. |
| R-40 performance | PASS | No images or iframes. Same-origin only, script at the end of `body`, no third-party request. Two preloaded font files, 75 KB total. No Lighthouse or Web Vitals numbers were measured or claimed. |

## Block 2: Purpose-Gate

| Rule | Result | Reason written down |
|---|---|---|
| R-01 / R-29 color | PASS | Sabit's indigo, sky blue and amber plus its error red, each tied to a state or to the brand band. See DESIGN.md. No gradient. |
| R-04 icons | PASS | None. The status dot marks a real state (running). |
| R-06 type | PASS | Plus Jakarta Sans for the wordmark and headings, Inter for body: Sabit's own fonts, so brand character is the reason. Self-hosted (75 KB, SIL OFL, licences in `web/fonts/`), preloaded, `font-display: swap`. Mono only for ids, times, counts and tool output. No uppercase or tracked labels. |
| R-07 / R-10 / R-12 / R-13 | PASS | No grid background, glass, shadow or glow. |
| R-08 arrows | PASS | The `▸` before tool calls was removed. "to" is written out in handoffs. |
| R-09 badges | PASS | Status badges show real item states. The run-state pill shows the swarm state. No decorative badge. |
| R-14 cards | PASS | Agent cards and item rows are one kind of record each, so identical shape is correct. Hierarchy is the state, shown by the rail and the track. |
| R-19 animation | PASS | One 150 ms color transition. Nothing loops. Matches MOTION 1. |
| R-22 illustration | PASS | None. |

## Block 3: Liveliness

| Check | Result |
|---|---|
| Dials set and consistent | PASS: 1 / 2 / 1. Rhythm 2: header rail, alert band, two-column body, item rows, a table. |
| Focal point | PASS: alerts come first and are the only red or amber blocks. Without alerts the feed leads. |
| Structural whitespace | PASS: 4 / 8 / 16 / 24 spacing scale; tight inside records, wide between regions. |
| One accent | PASS: sky blue marks running, focus and the current stage; indigo carries the brand and the primary action. |
| Identity motif | PASS: the stage track on Sabit's indigo header, plus the two-tone wordmark. A row of eight segments in the header counts items per stage; the same eight segments sit on each item. |
| Design Read declared | PASS: see top. |

## Block 4: Craftsmanship and quality locks

| Check | Result |
|---|---|
| C-1 to C-5, R-05 | PASS. Items are rows, not a kanban template. The board repeated what the track shows, so it was removed. |
| R-11 radius | PASS: 8 on controls (the site's default), 12 on containers (its medium), full only on the one pill. |
| R-15 / R-16 | PASS: buttons are Pause, Resume, New goal, Add goal, Cancel, Send reply, Retry. No buzzwords. |
| R-20 / R-30 | PASS: not a clone of a known product. |
| R-21 / R-29 | PASS: theme follows the system; palette is neutrals, one accent, two state colors. |
| R-31 | PASS: reasons are in DESIGN.md. |

## Extended UX supplement (operate mode)

| U-rule | Result | Evidence |
|---|---|---|
| U-01 to U-04, U-06 | PASS | No heading restated, no text explaining a control, no welcome or intro. |
| U-05 | PASS | No helper text. The Run placeholder was removed. |
| U-07 to U-09 | PASS | Empty lines are at most 8 words ("No events yet. Add a goal to start." is 8). Errors say what failed. No apologies. |
| U-12 to U-16 | PASS | One legend for the graph encoding (a constraint the user cannot guess), one note on reversing a decision. Item counts appear once, in the rail. |
| U-15 | PASS | The board column counts duplicated the rail and were removed. The dialog heading and its trigger share the words "New goal" on purpose: the heading is the field's label. |
| U-17 | PASS | Terms follow CONTEXT.md (item, goal, run, handoff, escalation, decision). Rows added there. |
| U-18 | PASS | No "please", "simply", "easily". |

### Copy inventory (visible text, operate mode)

| Location | Text | Role | Words | Why it stays |
|---|---|---|---|---|
| Header | Sabit Hive | title | 2 | Names the tool |
| Header | Connecting, Idle, Running n, Paused, Monitor only, Reconnecting, Server unreachable | state | 1 to 3 | The one place the swarm state shows |
| Header | autonomy full, credits 1.2 of 50 | state | 3 to 5 | Mode and spend decide whether to intervene |
| Header | Pause, Resume, New goal | action | 1 to 2 | The actions |
| Rail | stage names, counts, flag word | state | 1 to 2 each | Where work piles up |
| Agents | Agents, agent names, Idle or mode on item | label, state | 1 to 4 | Who is doing what |
| Tabs | Feed, Items, Interactions, Decisions | label | 1 | Views |
| Filters | Agent, Item, Run, All, Tool calls, Follow | label | 1 to 2 | Controls |
| Feed | event text from agents, Started x, Finished, Failed, Task, Result, Input, Output, More | data | n/a | The data itself |
| Feed empty | No events yet. Add a goal to start. / No events match these filters. / Loading events. / Could not load events. Reload the page. | state, error | 3 to 8 | Each names the cause and the next step |
| Items | id, title, stage, owner, status, REQ, size, "2 handoffs, 1 question" | data | n/a | The data itself |
| Items empty | No items. Add a goal. | state | 4 | Names the next step |
| Interactions | Solid handoff, dashed question, dotted answer. Line width is count. | help | 11 | Encoding the user cannot guess; was 22 words including a source sentence |
| Interactions | Latest 15, column headers, No interactions yet. | label, state | 1 to 4 | Table needs headers |
| Decisions | To reverse a decision, add a goal. | help | 7 | Constraint the user cannot guess; was 13 words |
| Decisions | No decisions yet. | state | 3 | Empty |
| Alert | Swarm paused + reason, Goal x was not planned, Planning failed repeatedly. Check the feed, then retry., Reply, Send reply, Retry | state, action | 3 to 10 | Recovery path; the stuck-goal line was 17 words |
| Dialog | New goal (label), Cancel, Add goal | label, action | 1 to 2 | Replaces a 7-word question and a repeated heading; "Send to PO" became "Add goal" |

Cuts measured on strings changed in this pass: legend 22 to 11, decisions note 13 to 7, stuck-goal alert 17 to 9, dialog 11 to 2 (heading and question merged). The `▸`, the Run placeholder, and the "Needs the user:" prefix were also removed. A total word count before and after was not taken.

## Not done or not measured

- Core Web Vitals and Lighthouse: not measured.
- Screen reader testing (VoiceOver, NVDA): not done. axe-core and the keyboard run are automated checks only.
- Browsers: Chrome only.
- The interaction graph is hidden below 620 px; the table beside it carries the same facts.
- Pixel review was done on screenshots at 1280, 768 and 360 px in light and dark by the assistant, not by a designer.


## Pass 2: lists, interaction map, toasts (Delivery Gate)

Run on a monitor-only copy against the live `sabit-academy` project, in Chromium at 1280 and 390 px, light and dark. Evidence is a scripted click-through plus screenshots read by the assistant. Not a designer review.

Dials unchanged: ENERGY 1 / RHYTHM 2 / MOTION 1 (a 150 ms toast fade is the only addition).

| Rule | Result | Evidence |
|---|---|---|
| R-02 | PASS | No em dash in the new text. |
| R-03 | PASS | No horizontal overflow at 1280 or 390 px (`scrollWidth - clientWidth` is 0 in all three runs). Tables become cards below 620 px. Controls, header sort buttons, run links and disclosure summaries are 44 px tall. |
| R-17, R-18, R-36, R-38 | PASS | Counts come from the event log. Nothing invented. |
| R-24, R-26 | PASS | Every new control acts: view switch, order button, search, column sort, Show more, run link, View, agent node, Clear, Toasts, toast open and dismiss. |
| R-25 | PASS | New text uses existing token pairs. A faded agent box (no interactions) uses 72% opacity to stay above 4.5:1 in light and dark. |
| R-27 | PASS | Each list has loading ("Loading events."), empty ("No tasks yet.", "No tool calls yet.", "No interactions yet.") and no-match ("Nothing matches.") states; load failure keeps "Could not load events. Reload the page." |
| R-32, R-39 | PASS | Agent boxes are `role=button` with `tabindex=0` and an accessible name, operated with Enter and Space (tested). Focus ring on every new control. Sort state in `aria-sort`. `cursor: pointer` on every new control. Toast region is `aria-live=polite`; Escape dismisses a focused toast. |
| R-34 | PASS | Every new surface checked in dark. |
| R-35 | PASS | Click-through, 51 checks over three runs (1280 light, 390 light, 1280 dark), 0 console errors: toast appears for a live `run_start` and shows agent, item, mode and run; clicking it filters Events to that run and removes it; muting stops toasts; a toast leaves after 6 s; Tasks order flips and the button label follows; Tasks search narrows (6 of 26 for "frontend"); an unmatched search shows "Nothing matches."; sorting by Agent sets `aria-sort`; Tool calls search narrows; Events show newest first; Interactions search narrows; an agent box filters by keyboard and Clear removes the filter; Items search narrows. |
| R-01, R-04, R-06 to R-10, R-12 to R-14, R-19, R-22 | PASS | No gradient, glow, glass, badge capsule, grid, icon set or illustration added. The only arrows are sort arrows, which show the sort direction. Motion: the toast fade, off under reduced motion. Reasons are in DESIGN.md. |
| R-11 | PASS | Boxes and buttons use the 8 and 12 radius already in the system; the agent boxes use 10. |
| R-29, R-31 | PASS | No new colors: accent for running and the latest edge, muted for the rest. Reasons are written in DESIGN.md. |
| U-01 to U-04, U-06 | PASS | The map legend is a key with three line samples and "Width is count". No sentence under a heading. |
| U-07 to U-09 | PASS | Empty and error lines are at most 8 words, no apology. |
| U-15 | PASS | The count of rows appears once per list. |
| U-17 | PASS | "Task", "Tool call", "Run", "Item" follow CONTEXT.md. |
| U-18 | PASS | No filler words. |

### Copy inventory (new or changed)

| Location | Text | Role | Words | Why it stays |
|---|---|---|---|---|
| Header | Toasts on, Toasts off | action, state | 2 | Switch and its state in one control |
| Toast | agent name; Started BL-025; work · r0020; Dismiss (aria-label) | state | 2 to 3 | The event the user asked to be told about |
| Feed | Events, Tasks, Tool calls | label | 1 to 2 | View switch |
| Feed | Search (placeholder and label) | label | 1 | Field name |
| Feed | Newest first, Oldest first, Sort by time | action, state | 2 to 3 | Order control shows its state |
| Feed | 23 tasks, 683 tool calls, 6 of 26 tasks | state | 2 to 4 | Result count |
| Feed | No tasks yet. No tool calls yet. Nothing matches. | state | 2 to 4 | Empty and no-match |
| Tasks | Started, Agent, Item, Mode, Run, Status, Time taken, Tools, Credits, Details, View, Task, Result, Show 200 more | label, action | 1 to 3 | Column headers and disclosure |
| Tool calls | Time, Agent, Item, Run, Tool, Result, Details, View, Input, Output | label | 1 | Column headers and disclosure |
| Interactions | Search, Newest first, 30 interactions, 8 of 31 interactions, po × (clear), Nothing matches. | label, state, action | 1 to 4 | Same pattern as the feed |
| Interactions | handoff, question, answer, Width is count | help | 1 to 3 | The encoding of the map; replaces an 11-word sentence |
| Items | Search | label | 1 | Field name |

Words before and after on the Interactions tab help text: 11 to 3 (the key shows what the sentence said).

Replaces the rows for Filters, Interactions and Feed empty in the first inventory.

### Not done or not measured
- Core Web Vitals, screen reader testing, other browsers: not done, as in pass 1.
- Toasts only fire for the project on screen. A run starting in another project does not toast.
- The Items tab has search but no sort; its order is by stage.
