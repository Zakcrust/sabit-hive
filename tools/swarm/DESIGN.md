# Sabit Hive: design direction

Sabit Hive is the monitor and scheduler for Sabit's agent team. Colors, type and radius come from sabitcommunity.org (its own stylesheet), so the tool reads as part of Sabit. The name comes from the swarm: a hive is where the swarm lives.

**Design Read:** internal operations console for the person who runs the hive, in Sabit's visual language, dial ENERGY 1 / RHYTHM 2 / MOTION 1.

Naming: the product is Sabit Hive. Code, agent ids (`swarm-*`), `tools/swarm/` and `swarm.config.json` keep the old name on purpose, so nothing that already works is renamed. "Runs on Kiro CLI" may appear in docs; "Kiro" is not part of the product name because it is AWS's trademark.

## Purpose and focal point
Answer two questions at a glance: is anything waiting on me, and what is each agent doing. The first beats the second. An escalation, a paused hive, or a stuck goal is the focal point of every screen; with none, the live feed and the agent list carry it.

## Identity
- **Wordmark, text only:** "Sabit" in white and "Hive" in Sabit's sky blue, Plus Jakarta Sans Bold, on Sabit's deep indigo header band. No logo or mascot until Sabit supplies one.
- **Motif, the stage track:** the product is a pipeline: spec, mockup, api, build, verify, uat, userdocs, done. A row of eight equal segments in the header counts items per stage. The same eight segments sit on each item and mark where it stands. Nothing else is decorative.

## Color (all values from sabitcommunity.org unless marked)
| Role | Light | Dark | Used for |
|---|---|---|---|
| Brand | `#12014e` (primary) | same | Header band, primary button in light theme |
| Accent | `#0284c7` marks, `#0369a1` text (darker shade of the site's secondary, needed for 4.5:1) | `#39b8fd` | Running, current stage, focus, primary button in dark |
| Attention | `#8a5a00` on a 14% tint of `#f59e0b` (the site's tertiary) | `#f5b73b` on a dark tint | Needs review, blocked, paused |
| Alarm | `#ba1a1a` (the site's error) on a light tint | `#ffb4ab` on a dark tint | Escalated, failed |
| Surface | `#f7f9fb` page, `#ffffff` cards | `#0c0819` page, `#151030` cards (dark values are ours; the site has no dark theme) | Backgrounds |
| Text | `#191c1e`, muted `#45464d`, control edge `#76777d` | `#eceef0`, `#b9bbc9`, `#8c8fa6` | Body, secondary, control borders |

Each color is a state the operator reacts to; done work stays neutral. Theme follows the system setting. Contrast is computed for every pair in both themes (see the report).

## Type
Plus Jakarta Sans for the wordmark, headings and item titles. Inter for body text. Both are the site's fonts, self-hosted from `web/fonts/` (SIL Open Font License, texts alongside) so no request leaves the machine and nothing blocks rendering. System mono only for ids, times, counts and tool output. Hierarchy comes from size and weight, never from uppercase or tracking.

## Space and shape
Scale 4 / 8 / 16 / 24 / 40 (the site uses 4 / 12 / 24 / 48; ours stays on multiples of 4 for denser data). Radius: 8 on controls (the site's default), 12 on containers (the site's medium), full only on the run-state pill. No shadow, glow or blur.

## Motion
None except a 150 ms color change on state (the site's default duration) and a 150 ms fade-in on a toast, all off when the system asks for reduced motion. A toast is the one thing that appears without the user acting, so it must be noticed. It leaves after 6 seconds, or stays while hovered or focused.

## Reasons (R-31)
- Indigo header: it is Sabit's primary and gives the page its one strong shape; the rail on it needs light-on-dark colors, so those are fixed in both themes.
- Rail in the header: shows where work piles up without opening a tab.
- Items as rows, not columns: a column board repeats the stage the track already shows, and rows reflow to a phone without sideways scroll.
- Feed chips are plain text: filtering lives in the filter bar and the agent list, so each action has one control.
- Agent cards are identical on purpose: same kind of thing; state is the only difference to show.
- The interaction graph hides below 620 px: its labels are unreadable at that width and the table beside it holds the same facts.

## Reasons for the lists, the map and toasts
- **Events, Tasks, Tool calls as one segmented control:** they are three views of the same log, so one control with one search box, one set of filters and one order button serves all three. Tool calls used to be a checkbox that flooded the feed; as their own list they stay out of the way and can be sorted.
- **Tables sort by column header, and one button flips the time order:** the common question is "what happened last", so Newest first is one click; every other column is a header click with `aria-sort`.
- **Tasks are derived from `run_start` and `run_end` events:** no new endpoint, and a task still running shows no end time.
- **Search matches every word, in any order, across all text of a row:** the operator remembers fragments (an item id and a verb), not exact phrases.
- **Interaction map, router in the middle:** most handoffs go through the router, so spokes replace a tangle of chords. Agent names sit inside the boxes (empty circles with labels outside read as unlabeled). Edges are curved so that A to B and B to A, and handoff, question and answer between the same pair, do not lie on top of each other. A count badge appears only above 1; width also carries the count.
- **Choosing an agent narrows the list below:** the map says where the traffic is, the list says what was said. Hover and keyboard focus dim all other edges.
- **Below 620 px the map is hidden:** unreadable at that width. The list, as cards, holds the same facts.
- **Toasts for task starts only:** the user asked for it. They only show for events that arrive while the page is open, so loading a project never fires a burst. A header switch mutes them; the choice is kept in the browser.
- **Compact agent list:** nine agents at 44 px each (the tap target) instead of 60 px cards, so the list fits beside the feed without scrolling.
