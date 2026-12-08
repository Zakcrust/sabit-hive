# FigCraft Integration

Sabit Hive integrates `swarm-ux` with [FigCraft](https://github.com/storytold/figcraft) (`FigCraft.app` 0.20.0+ and `figcraft-cli mcp`) so the UX agent can build designs, sync design tokens/variables, export full-page PNG previews, and save `.figcraft` source files alongside the HTML mockups.

## 1. Prerequisites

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
| `link=disconnected` (runs headless) | `agent-connection.json` is missing. Open `FigCraft.app` and enable **Let AI agents use this window**. |
| `preview.png` not shown in Mockup gallery | Run `make mockups-index` and ensure `tools/swarm` was restarted after updating `web/app.js`. |
