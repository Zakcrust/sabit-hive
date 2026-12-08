# FigCraft Integration

Sabit Hive integrates `swarm-ux` with [FigCraft](https://github.com/storytold/figcraft) (`FigCraft.app` 0.20.0+ and `figcraft-cli mcp`) so the UX agent can build designs, sync design tokens/variables, export full-page PNG previews, and save `.figcraft` source files alongside the HTML mockups.

## 0. Pick a mode

| Mode | Where | Needs | Folder |
|---|---|---|---|
| **Headless** (servers, CI, no screen) | Ubuntu or any Linux server | only `figcraft-cli` | this project's `docs/design/`, set per project by `make figcraft-setup` |
| **Window** (you watch the agent) | a desktop with FigCraft.app 0.20.0+ | the app and `figcraft-cli` | the app's agent folder (`~/Documents/ArtCraft/Agents/FigCraft`) |

Headless is the default for the hive. It runs `figcraft-cli mcp --headless`: its own engine session with one untitled document, no window, CPU rendering.

## Headless setup (Ubuntu server)

1. **Get `figcraft-cli`.** Take it from a [release](https://github.com/storytold/figcraft/releases) if the Linux tarball ships the CLI, otherwise build it:
   ```bash
   sudo apt install -y build-essential pkg-config git
   curl --proto '=https' --tlsv1.2 -sSf https://sh.rustup.rs | sh -s -- -y && . "$HOME/.cargo/env"
   git clone https://github.com/storytold/figcraft ~/figcraft && cd ~/figcraft
   cargo build --release -p figcraft-cli      # target/release/figcraft-cli
   ```
   Put the binary somewhere stable, for example `~/.local/bin/figcraft-cli` or `/opt/figcraft/figcraft-cli`.
   **Older Ubuntu (20.04 and other glibc below 2.35).** The v0.20.0 binary needs glibc 2.35 and fails with `GLIBC_2.35 not found`. Do not upgrade the host for this. Install the release tarball and run the binary in a container with `scripts/figcraft-cli-docker.sh` (no network, only the folders named by the automation roots are mounted):
   ```bash
   gh release download v0.20.0 -R storytold/figcraft -p 'figcraft-*-linux-x86_64.tar.gz' -D /tmp/fc
   tar xzf /tmp/fc/figcraft-*-linux-x86_64.tar.gz -C /tmp/fc --wildcards '*/bin/figcraft-cli'
   mkdir -p ~/.local/lib/figcraft ~/.local/bin
   install -m 755 /tmp/fc/figcraft-*/bin/figcraft-cli ~/.local/lib/figcraft/figcraft-cli   # the real binary
   install -m 755 scripts/figcraft-cli-docker.sh ~/.local/bin/figcraft-cli                 # the wrapper MCP calls
   docker pull ubuntu:22.04
   ```
   The user running the agents must be in the `docker` group. On Ubuntu 22.04 or newer, install the binary directly to `~/.local/bin/figcraft-cli` and skip the wrapper.
2. **Fonts.** Text renders with FigCraft's bundled open fonts plus the system fonts. Install the fonts your `DESIGN.md` names (for example `sudo apt install fonts-inter`; the wrapper mounts `/usr/share/fonts` and `~/.fonts` read-only), or the previews fall back to another face.
3. **Register it per project.** From the project folder:
   ```bash
   FIGCRAFT_CLI=~/.local/bin/figcraft-cli make figcraft-setup
   ```
   `scripts/figcraft-setup.sh` finds the binary (`FIGCRAFT_CLI`, then `PATH`, then `~/.local/bin`, `/opt/figcraft`, `/usr/local/bin`, `~/figcraft/target/release`) and writes `.kiro/settings/mcp.json` in the project with both automation roots set to the project's own `docs/design/`:
   ```json
   {"mcpServers": {"figcraft": {"command": "/home/you/.local/bin/figcraft-cli",
     "args": ["mcp", "--headless",
              "--automation-read-root", "/home/you/sabit-hive-project/<name>/docs/design",
              "--automation-write-root", "/home/you/sabit-hive-project/<name>/docs/design"]}}}
   ```
   Other entries in that file are kept. The file holds absolute paths, so it is git-ignored. `make setup` runs the script too and skips quietly when the binary is missing; `STRICT=1 make figcraft-setup` fails instead. The project's workspace config overrides `~/.kiro/settings/mcp.json`, so a macOS entry there does not matter.
4. **Check it.** Start a `swarm-ux` run. Its first call is `agent_folders`, which must report `docs/design` of the project. The agent saves `docs/design/design.figcraft` and exports each full-page PNG to `docs/design/mockups/MK-###-slug/preview.png` directly. There is no copy step, and nothing outside the project is reachable.

Limits: every call is confined to those roots; a headless session starts with an empty document and keeps nothing between runs except the saved `.figcraft` file (the agent re-opens it); you review the result in the monitor (Docs, Mockup gallery), not in FigCraft. Nothing here has been run against a real `figcraft-cli` yet.

## 1. Prerequisites (window mode only)

1. **FigCraft desktop app (`0.20.0+`):**
   - Installed at `~/Applications/FigCraft.app` or `/Applications/FigCraft.app`.
   - Enable agent control in **FigCraft.app → Preferences › AI agents… → Let AI agents use this window** (or via ArtCraft Launcher *Settings › AI agents*). When enabled, FigCraft writes `agent-connection.json` to:
     - macOS: `~/Library/Application Support/FigCraft/agent-connection.json`
     - Linux: `~/.config/figcraft/agent-connection.json`
2. **`figcraft-cli` binary:**
   - Build from `https://github.com/storytold/figcraft`:
     ```bash
     cargo build --release -p figcraft-cli
     ```
   - To also build the matching `0.20.0` desktop binary from source:
     ```bash
     cargo build --release -p figcraft
     ```

## 2. MCP Configuration (Both Runners)

Both `agy` and `kiro-cli` connect to `figcraft-cli mcp` over stdio. The `--automation-read-root` and `--automation-write-root` flags **must match** the allowed AI-agent folder configured in `FigCraft.app` (default: `~/Documents/ArtCraft/Agents/FigCraft`):

```json
{
  "mcpServers": {
    "figcraft": {
      "command": "/path/to/storytold-figcraft/target/release/figcraft-cli",
      "args": [
        "mcp",
        "--automation-read-root", "/Users/<user>/Documents/ArtCraft/Agents/FigCraft",
        "--automation-write-root", "/Users/<user>/Documents/ArtCraft/Agents/FigCraft"
      ]
    }
  }
}
```

- **Antigravity (`agy`):** register in `~/.gemini/config/mcp_config.json`.
- **Kiro (`kiro-cli`):** register in `~/.kiro/settings/mcp.json`. `.kiro/agents/swarm-ux.json` enables `"@figcraft"` in `"tools"` and `"includeMcpJson": true`.

## 3. How Sabit Hive Uses FigCraft

0. In headless mode the startup log reads `app=not-found, link=disconnected`. That is expected: no app is used, and the scheduler does not depend on the link.
1. **Startup check (`tools/swarm/figcraft.go`):**
   - `make hive` checks `mcp_config.json` (for `agy`) or `mcp.json` (for `kiro`), verifies the `figcraft-cli` binary exists, checks for `FigCraft.app`, and checks `agent-connection.json` (or legacy relay ports `3055-3060`).
   - Logged at startup as: `figcraft: mcp=<bool> (<config>), app=<path>, link=<ready|disconnected>`.
2. **Auto-launch during `mockup` (`openFigCraftForAgent`):**
   - On macOS, when the scheduler starts `swarm-ux` (outside `go test`), Sabit Hive runs `open -a` on `~/Applications/FigCraft.app` (preferred) or `/Applications/FigCraft.app` so you can watch the design process live.
3. **Design & output files (`swarm-ux`):**
   - `swarm-ux` applies `.agents/skills/impeccable/SKILL.md` alongside the `antislop` skills.
   - Calls `agent_folders` first, creates/updates layers and variables in FigCraft, saves the `.figcraft` file in the allowed FigCraft write folder, and copies it to `docs/design/design.figcraft`.
   - Exports a **full-page PNG** (covering all state frames and breakpoints on each mockup page) and copies it to `docs/design/mockups/MK-###-slug/preview.png`.
   - If `figcraft` is unavailable or returns a connection/folder error, `swarm-ux` falls back to HTML mockups in `docs/design/mockups/` and notes that FigCraft sync was skipped.
4. **Mockup index & Monitor gallery:**
   - `make mockups-index` (`scripts/mockups-index.sh`) links `preview.png` in `docs/design/mockups/INDEX.md` (`[MK-###](MK-###-slug/index.html) ([preview](MK-###-slug/preview.png))`).
   - The monitor's **Docs → Mockup gallery** (`tools/swarm/web/app.js`, `style.css`) renders `preview.png` as the card thumbnail (falling back to the HTML `<iframe>` when no PNG exists) and includes a **Preview PNG** link.

## 4. Troubleshooting

| Symptom | Cause & Fix |
|---|---|
| *Preferences › AI agents…* missing in `FigCraft.app` | Installed app is older (e.g. `0.6.0`). Build or install `FigCraft 0.20.0+` (`cargo build --release -p figcraft`) and replace the `.app`. |
| `figcraft` MCP returns folder-root mismatch | `--automation-read-root` / `--automation-write-root` in `mcp_config.json` / `mcp.json` does not match `FigCraft.app` Preferences › AI agents folders. Align both to `~/Documents/ArtCraft/Agents/FigCraft` (or add your projects folder in `FigCraft.app`). |
| `figcraft-cli not found` from `make setup` | Install the binary (headless setup, step 1) and run `FIGCRAFT_CLI=... make figcraft-setup`. |
| `agent_folders` shows another folder | The project's `.kiro/settings/mcp.json` is missing or stale. Re-run `make figcraft-setup` and restart the run. |
| Text looks wrong in previews | The font in `DESIGN.md` is not installed on the server. |
| `link=disconnected` (window mode only) | `agent-connection.json` is missing. Open `FigCraft.app` and enable **Let AI agents use this window**. |
| `preview.png` not shown in Mockup gallery | Run `make mockups-index` and ensure `tools/swarm` was restarted after updating `web/app.js`. |
