#!/usr/bin/env bash
# Run Sabit Hive as a background service for the current user.
#   Linux: a systemd user unit (sabit-hive.service).  macOS: a launchd agent (community.sabit.hive).
# It is a user service on purpose: the agents run agy or kiro-cli, which is logged in as you.
#
#   scripts/hive-service.sh install     build, write the service, start it, start at login/boot
#   scripts/hive-service.sh uninstall   stop it and remove the service (keeps the build and your settings)
#   scripts/hive-service.sh start|stop|restart|status|logs
#   scripts/hive-service.sh run         what the service runs; also usable in the foreground
#
# Settings: ${XDG_CONFIG_HOME:-~/.config}/sabit-hive/env (KEY=VALUE lines, created on install):
#   PATH       where agy/kiro-cli, go, node, docker and make are found (copied from the installing shell)
#   HIVE_ADDR  listen address, default 127.0.0.1:7777
#   HIVE_ARGS  extra flags, for example --no-run
#   SWARM_TOKEN, SWARM_RUNNER, SWARM_AGY_BIN, SWARM_KIRO_BIN, TELEGRAM_BOT_TOKEN, TELEGRAM_ALLOWED_CHAT_IDS  as in the README
set -euo pipefail

ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
SELF="$ROOT/scripts/hive-service.sh"
BIN="$ROOT/tools/swarm/bin/swarm"
CONF="${XDG_CONFIG_HOME:-$HOME/.config}/sabit-hive"
ENVF="$CONF/env"
UNIT=sabit-hive
LABEL=community.sabit.hive
OS=$(uname -s)

die() { echo "hive-service: $*" >&2; exit 1; }

build() {
  command -v go >/dev/null || die "go is not on PATH (needed to build the scheduler)"
  (cd "$ROOT/tools/swarm" && go build -o bin/swarm .)
}

write_env() {
  [ -f "$ENVF" ] && return 0
  mkdir -p "$CONF"
  ( umask 077
    {
      echo "# Sabit Hive service settings. Restart after editing: make hive-restart"
      echo "PATH=$PATH"
      echo "# HIVE_ADDR=127.0.0.1:7777"
      echo "# HIVE_ARGS="
      echo "# SWARM_TOKEN="
      echo "# SWARM_RUNNER=auto"
      echo "# SWARM_AGY_BIN="
      echo "# SWARM_KIRO_BIN="
      echo "# TELEGRAM_BOT_TOKEN="
      echo "# TELEGRAM_ALLOWED_CHAT_IDS="
    } > "$ENVF" )
  echo "wrote $ENVF"
}

systemd_user() {
  # Over ssh or su the user session variables are often missing.
  : "${XDG_RUNTIME_DIR:=/run/user/$(id -u)}"; export XDG_RUNTIME_DIR
  : "${DBUS_SESSION_BUS_ADDRESS:=unix:path=$XDG_RUNTIME_DIR/bus}"; export DBUS_SESSION_BUS_ADDRESS
  systemctl --user "$@"
}

unit_path() { echo "${XDG_CONFIG_HOME:-$HOME/.config}/systemd/user/$UNIT.service"; }
plist_path() { echo "$HOME/Library/LaunchAgents/$LABEL.plist"; }
mac_log() { echo "$HOME/Library/Logs/sabit-hive.log"; }
linux_log() { echo "${XDG_STATE_HOME:-$HOME/.local/state}/sabit-hive/hive.log"; }
# The address the service will listen on: the env file wins over the calling shell.
service_addr() { ( [ -f "$ENVF" ] && . "$ENVF"; echo "${HIVE_ADDR:-127.0.0.1:7777}" ); }
mac_domain() { echo "gui/$(id -u)"; }

xml() { printf '%s' "$1" | sed -e 's/&/\&amp;/g' -e 's/</\&lt;/g' -e 's/>/\&gt;/g'; }

cmd_run() {
  [ -x "$BIN" ] || die "$BIN is missing. Run: scripts/hive-service.sh install"
  if [ -f "$ENVF" ]; then set -a; . "$ENVF"; set +a; fi
  # HIVE_ARGS is split on spaces on purpose
  # shellcheck disable=SC2086
  exec "$BIN" --root "$ROOT" --addr "${HIVE_ADDR:-127.0.0.1:7777}" ${HIVE_ARGS:-}
}

cmd_install() {
  build
  write_env
  case "$OS" in
    Linux)
      command -v systemctl >/dev/null || die "systemd is not available. Run scripts/hive-service.sh run under your own supervisor"
      mkdir -p "$(dirname "$(unit_path)")" "$(dirname "$(linux_log)")"
      cat > "$(unit_path)" <<EOF
[Unit]
Description=Sabit Hive (agent team and monitor)

[Service]
Type=simple
ExecStart=$SELF run
Restart=on-failure
RestartSec=5
TimeoutStopSec=60
StandardOutput=append:$(linux_log)
StandardError=append:$(linux_log)

[Install]
WantedBy=default.target
EOF
      systemd_user daemon-reload
      systemd_user enable "$UNIT.service"
      systemd_user restart "$UNIT.service"
      if [ "$(loginctl show-user "$USER" -p Linger --value 2>/dev/null || true)" != "yes" ]; then
        echo "Note: without lingering the service stops when you log out and starts at your next login."
        echo "      To keep it running across logouts and start it at boot: sudo loginctl enable-linger $USER"
      fi
      ;;
    Darwin)
      mkdir -p "$HOME/Library/LaunchAgents" "$HOME/Library/Logs"
      cat > "$(plist_path)" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>$LABEL</string>
  <key>ProgramArguments</key>
  <array><string>$(xml "$SELF")</string><string>run</string></array>
  <key>WorkingDirectory</key><string>$(xml "$ROOT")</string>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><true/>
  <key>ThrottleInterval</key><integer>5</integer>
  <key>StandardOutPath</key><string>$(xml "$(mac_log)")</string>
  <key>StandardErrorPath</key><string>$(xml "$(mac_log)")</string>
</dict>
</plist>
EOF
      launchctl bootout "$(mac_domain)/$LABEL" 2>/dev/null || true
      launchctl bootstrap "$(mac_domain)" "$(plist_path)"
      launchctl enable "$(mac_domain)/$LABEL"
      ;;
    *) die "unsupported system: $OS" ;;
  esac
  echo "Sabit Hive is running as a service. Open http://$(service_addr)"
  echo "Logs: scripts/hive-service.sh logs    Settings: $ENVF"
}

cmd_uninstall() {
  case "$OS" in
    Linux)
      systemd_user disable --now "$UNIT.service" 2>/dev/null || true
      rm -f "$(unit_path)"
      systemd_user daemon-reload 2>/dev/null || true
      ;;
    Darwin)
      launchctl bootout "$(mac_domain)/$LABEL" 2>/dev/null || true
      rm -f "$(plist_path)"
      ;;
    *) die "unsupported system: $OS" ;;
  esac
  echo "Service removed. Kept: $BIN and $CONF"
}

cmd_start() {
  case "$OS" in
    Linux) systemd_user start "$UNIT.service" ;;
    Darwin) launchctl bootstrap "$(mac_domain)" "$(plist_path)" 2>/dev/null || launchctl kickstart "$(mac_domain)/$LABEL" ;;
    *) die "unsupported system: $OS" ;;
  esac
}

cmd_stop() {
  case "$OS" in
    Linux) systemd_user stop "$UNIT.service" ;;
    Darwin) launchctl bootout "$(mac_domain)/$LABEL" ;;
    *) die "unsupported system: $OS" ;;
  esac
}

# restart rebuilds first, so "git pull && make hive-restart" updates a running install.
cmd_restart() {
  build
  case "$OS" in
    Linux) systemd_user restart "$UNIT.service" ;;
    Darwin) launchctl kickstart -k "$(mac_domain)/$LABEL" 2>/dev/null || launchctl bootstrap "$(mac_domain)" "$(plist_path)" ;;
    *) die "unsupported system: $OS" ;;
  esac
}

cmd_status() {
  case "$OS" in
    Linux) systemd_user status "$UNIT.service" --no-pager || true ;;
    Darwin) launchctl print "$(mac_domain)/$LABEL" 2>&1 | head -25 ;;
    *) die "unsupported system: $OS" ;;
  esac
}

cmd_logs() {
  case "$OS" in
    Linux) exec tail -n 100 -f "$(linux_log)" ;;
    Darwin) exec tail -n 100 -f "$(mac_log)" ;;
    *) die "unsupported system: $OS" ;;
  esac
}

case "${1:-}" in
  run) cmd_run ;;
  install) cmd_install ;;
  uninstall) cmd_uninstall ;;
  start) cmd_start ;;
  stop) cmd_stop ;;
  restart) cmd_restart ;;
  status) cmd_status ;;
  logs) cmd_logs ;;
  *) sed -n '2,15p' "$0" | sed 's/^# \{0,1\}//'; exit 2 ;;
esac
