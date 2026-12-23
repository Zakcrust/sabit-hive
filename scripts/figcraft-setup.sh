#!/usr/bin/env bash
# Register FigCraft's headless MCP server for THIS project in .kiro/settings/mcp.json.
# Both automation roots are this project's docs/design folder, so the design agent writes the .figcraft file
# and the preview PNGs straight to their final places and nothing outside the project is reachable.
# Needs the figcraft-cli binary (FIGCRAFT_CLI, PATH, or a usual install folder). Without it this exits 0 and says so,
# unless STRICT=1. Existing entries other than "figcraft" in the file are kept.
set -euo pipefail
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
bin="${FIGCRAFT_CLI:-}"
if [ -z "$bin" ]; then
  bin="$(command -v figcraft-cli 2>/dev/null || true)"
fi
if [ -z "$bin" ]; then
  for c in "$HOME/.local/bin/figcraft-cli" /opt/figcraft/figcraft-cli /usr/local/bin/figcraft-cli "$HOME/figcraft/target/release/figcraft-cli" "$HOME/storytold-figcraft/target/release/figcraft-cli"; do
    [ -x "$c" ] && { bin="$c"; break; }
  done
fi
if [ -z "$bin" ] || [ ! -x "$bin" ]; then
  echo "figcraft-cli not found: FigCraft is skipped (set FIGCRAFT_CLI=/path/to/figcraft-cli; see .agents/docs/figcraft.md)"
  [ -n "${STRICT:-}" ] && exit 1
  exit 0
fi
dir="$root/docs/design"
mkdir -p "$dir/mockups" "$root/.kiro/settings" "$root/.gemini"
for cfg in "$root/.kiro/settings/mcp.json" "$root/.gemini/mcp_config.json"; do
python3 - "$cfg" "$bin" "$dir" <<'PY'
import json, os, sys
cfg, binp, d = sys.argv[1:4]
data = {}
if os.path.exists(cfg):
    try:
        data = json.load(open(cfg))
    except Exception:
        sys.exit("refusing to overwrite unreadable " + cfg)
data.setdefault("mcpServers", {})["figcraft"] = {
    "command": binp,
    "args": ["mcp", "--headless", "--automation-read-root", d, "--automation-write-root", d],
}
json.dump(data, open(cfg, "w"), indent=2)
open(cfg, "a").write("\n")
PY
echo "figcraft: headless MCP registered in $cfg (roots: $dir, binary: $bin)"
done
