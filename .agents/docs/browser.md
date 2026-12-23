# Headless browser (`@browser`)

Sabit Hive ships its own browser for agents: an MCP server over stdio in `tools/browser-mcp/` (Node, `playwright-core`). It exists because installing Playwright's browsers fails on hosts Playwright does not support (for example Ubuntu 20.04), and because versions drift between projects. The hive's browser needs no download. It finds a Chromium that is already installed.

## Set up

```
make browser-setup     # npm ci in tools/browser-mcp, downloads no browser
make browser-check     # start Chromium, load a page, take a screenshot
make browser-test      # the server's own tests
```

`make hive-install` and `make hive-restart` run the install step when `node_modules` is missing. The **More** menu in the monitor shows an amber dot only when the check fails. Choose **Check the browser** there to run it again.

## Which Chromium

First match wins: `BROWSER_MCP_CHROMIUM`, `PW_CHROMIUM_PATH`, the Playwright cache `~/.cache/ms-playwright` (the revision closest to the pinned `playwright-core`, headless shell first), then `chromium`, `chromium-browser`, `google-chrome` on `PATH`. It retries with `--no-sandbox` only when the sandbox itself fails.

## How agents get it

At start-up and at project creation the hive writes `mcpServers.browser` into `<project>/.kiro/settings/mcp.json` (for `kiro-cli`), `<project>/.gemini/mcp_config.json` (workspace-scoped for `agy`), and `~/.gemini/antigravity/mcp_config.json` (user-level for `agy`, omitting `BROWSER_MCP_ROOT` so `server.mjs` resolves each project's root from `process.cwd()`). Other servers and fields in those files are kept. An entry the hive did not write (no `SABIT_HIVE_MANAGED` in its `env`) is left alone. A `disabled` flag is kept. An unreadable file is not touched. Nothing is written until `make browser-setup` has run.

For `kiro-cli`, an agent opts in with `"@browser"` in `tools` and `"includeMcpJson": true`. Today: `swarm-ux`, `swarm-frontend`, `swarm-qa`, `swarm-tech-writer` (software-engineering and software-engineering-fde) and `swarm-recorder`, `swarm-builder`, `swarm-parity` (legacy-migration). `includeMcpJson` also starts the MCP servers in your user-level `~/.kiro/settings/mcp.json`. For `agy`, ensure `agy` is on `PATH` (or set `SWARM_AGY_BIN` in `.env`); Antigravity reads `~/.gemini/antigravity/mcp_config.json`.

## Tools

`navigate`, `back`, `snapshot` (accessibility tree with `[ref=eN]` handles), `screenshot`, `resize`, `emulate`, `click`, `hover`, `fill`, `press_key`, `select_option`, `wait_for`, `evaluate`, `page_text`, `console`, `network`, `tabs`, `serve`, `status`, `close`. Calls run one at a time, time out after 90 s, and the browser closes after 10 idle minutes (`BROWSER_MCP_IDLE_MINUTES`).

## Limits

Agents run headless with `curl` and `wget` denied, so the browser must not become a way out to the internet.

- It reaches loopback and `file:` URLs inside the project only. Other hosts need `BROWSER_MCP_ALLOW_HOSTS` (`*` allows all). The rule is enforced in Chromium itself (a dead proxy plus a bypass list for the allowed hosts, WebRTC leaks off), because a request filter alone does not see redirects. A request filter and a WebSocket filter remain as a second layer.
- Screenshots are saved only under the project's media folders and `docs/backlog/reports`, image extensions only. This bypasses an agent's own write scope, which is why the folders are fenced.
- It cannot start a server that keeps running, because agents cannot run commands that do not exit. `serve` hosts a built or static folder on loopback. A dynamic app needs a finite make target or you.
- It does not fix `playwright test` in a project. That uses the project's own Playwright and `PW_CHROMIUM_PATH`. A new project's `.env` gets `PW_CHROMIUM_PATH` filled in at creation: the variable if the hive has it set, else the newest `chromium-*/chrome-linux64/chrome` in `~/.cache/ms-playwright`, else empty. Existing projects keep their `.env`.
