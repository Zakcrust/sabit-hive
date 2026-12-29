---
title: The monitor
section: Use it
order: 1
summary: A tour of the web monitor: what the header says, the board, the team, and every tab, with screenshots.
---
The monitor is the page at <http://127.0.0.1:7777>. It is built to answer one question first: **is anything waiting on me?** Everything else is one click away. It works in light and dark, and it is compact on a phone. The screenshots here come from a demo hive with made-up projects.

![The monitor: a status panel that says BL-004 needs a decision, the team on the left and the board on the right](assets/img/monitor-board.png)

## The header

Left to right: the project switcher, a **status pill**, **Pause** or **Resume**, **New goal**, and **More**.

| Control | Does |
|---|---|
| Project | Switch projects. A project that needs you says so in the list. With one project, its name is shown instead |
| Status pill | `Working`, `3 agents working`, `Needs you`, `Paused`, `Setting up`, `Idle`, or `Reconnecting` when the page lost the server |
| Pause, Resume | Stop starting new work. A run in progress finishes |
| New goal | Describe what you want done. The one action you use most |
| More | New project, Manage this project, Production, Email notifications, Check the browser, and a link to this documentation |

![The More menu](assets/img/monitor-menu.png)

A small amber dot on **More** appears only when the [headless browser](browser.html) fails its check.

## The status panel

Under the header, one sentence says where things stand and what to do about it. It changes colour with the situation: red when you must act, amber when the team is paused, blue when agents are working.

- **"BL-004 needs your decision"** with a **Go to it** button that scrolls to the card and puts the cursor in the reply box.
- **"frontend is working"** with the item it is on and how many items are done.
- **"Setup failed"**, **"Agents are on hold"**, **"A goal could not be planned"**, **"Paused"**, each with the button that fixes it (**Retry setup**, **Retry**, **Resume**).
- **"Nothing here yet"** in a new project, with a button to describe a goal.

On the right: a progress bar, how many items need you, are working and are up next, and the credits used today.

### The stage strip

The strip under the sentence has one segment per stage of the preset, with how many items sit there and one word: `needs you`, `in review`, `waiting` or `working`. Hover a stage to read what it means in plain words. Choose a stage to show only its items on the board, and choose it again to clear the filter.

## The board

The board is the home view. Every backlog item is a card, grouped by who has to act next.

| Lane | Holds |
|---|---|
| **Needs you** | Items waiting for your decision. The reply box is on the card |
| **Working now** | An agent is on it |
| **Up next** | Queued, or waiting for an answer or a review |
| **Done** | Finished. It opens by itself when everything is done |

Lanes with nothing in them are not shown. Each card shows the id and title, a plain status (`Queued`, `In progress`, `Waiting for an answer`, `Waiting for review`, `Needs you`), a stage bar with the step ("Build, step 4 of 8"), the owner, whether it is working now, the last handoff, and a **History** list of every handoff and question.

![A card in Needs you with its reply box, next to a card being worked on](assets/img/monitor-board-history.png)

The page is not redrawn when new data arrives. Cards are updated in place, so a half-typed reply, an open History and your scroll position stay as they are.

### Replying

A card in **Needs you** shows why it is waiting. Type your answer and choose **Send reply**. For a mockup review the card has **Open mockups**, and the button reads **Approve** until you type a change, then **Request changes**. See [Goals and escalations](goals-and-escalations.html).

### Your first goal

In a project with no items the board shows a box: **What should the team do?** It has an example you can use, and three lines on what happens next.

## The team

The left column lists the agents of the project's preset and what each is doing. A working agent shows its mode and item. Choosing an agent opens **Activity** filtered to it. On a phone the team is folded behind **Show**.

## Activity

Every message, tool call and result, handoff, question, answer and escalation, live. It has three lists: **Events**, **Tasks** (one row per run) and **Tool calls**. Filter by agent, item or run, search, and flip the order. **Follow** keeps the newest event in view.

![The Tool calls list: time, agent, item, run, tool, result and a View button](assets/img/monitor-activity-tools.png)

## Interactions

A graph and a table of who handed work to or asked whom. It shows which roles carry the flow and where questions pile up. Choose an agent in the graph to narrow the table.

![The Interactions graph](assets/img/monitor-interactions.png)

## Decisions

The records in `docs/decisions/`. Read these to see what the team assumed on your behalf. Each shows its id and title, an *(assumption)* tag when it was a guess, who wrote it, the date and the file. To reverse a decision, add a goal.

![The Decisions tab](assets/img/monitor-decisions.png)

## Docs

Everything the team wrote, read-only and rendered in the page: requirements, a backlog board, the brief and design system, a mockup gallery, the ERD and other Mermaid diagrams, the API file, decisions, ADRs and user docs. Search filters by title or path. Mermaid is drawn by a bundled copy of the library in a sandboxed frame with no network access.

![The Docs tab showing the ERD, drawn from a Mermaid diagram](assets/img/docs-erd.png)

### Mockup gallery

Every mockup as a thumbnail, with its status and requirement. Open one to review it.

![The mockup gallery: three mockups with status and requirement](assets/img/docs-gallery.png)

### Page and mockup sizes

An HTML page or mockup opens at an exact device size. **360**, **768** and **1280** lay the page out at that real width (and a device-like height), so its responsive layout is the one that device gets, and the frame is scaled down to fit the panel. **All** shows the three together (stacked when side by side would be too small). **Width** takes any size from 280 to 2560 px, **Actual size** shows 100% and scrolls, and **Fit** follows the panel.

![A mockup at 360, 768 and 1280 px stacked in the viewer](assets/img/viewer-all.png)

## Files and Output

Presets with uploads or outputs add two tabs. **Files** takes your files into the project, with progress and checks. **Output** lists what the team produced, with a download and a preview for each file. See [Thesis](thesis.html).

## Dialogs

**New goal** asks what the team should do, with the kinds of goal explained in place and an example for the project's kind of team.

![The New goal dialog with the goal kinds explained](assets/img/dialog-goal.png)

**New project** has the name rules next to the field and the kinds of team as cards with a description.

![The New project dialog with the kinds of team](assets/img/dialog-new-project.png)

**Manage this project** removes it from the monitor (the folder and database stay) or purges it (drops the database and deletes the folder). Both ask you to type the project name.

![The Manage dialog: Remove or Purge, with a typed confirmation](assets/img/dialog-manage.png)

## On a phone

The header keeps the project, **New goal** and **More**. The team is folded, the status panel is shorter, the lanes stack and cards are full width. **Pause** moves into **More**.

![The board on a 390 pixel wide screen](assets/img/monitor-mobile.png)

## Dark mode

The monitor follows the system colour scheme.

![The board in dark mode](assets/img/monitor-board-dark.png)

## Monitor-only mode

`make hive-monitor` reads every project's backlog and event log and starts no agents and no Telegram bot. Use it to look at a project, or to put the monitor on another machine that shares the project folders. The header has no Pause or New goal, and the email list is read-only.
