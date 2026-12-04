#!/usr/bin/env bash
# Start an isolated demo environment for recording the README screenshots and GIF.
#
# Everything runs on a separate tmux server (-L ocdemo) with its own HOME, so the
# recording never touches your tmux server, your OpenCode config, sessions, or tab
# lists, and shows no personal names, hostnames, or paths. Real OpenCode TUIs run
# in three sample projects (copied from scripts/demo/projects) and talk to a demo
# OpenCode background service started under the demo HOME.
#
# Usage: scripts/demo/setup.sh            (then scripts/demo/scenario.sh, then vhs)
#        scripts/demo/teardown.sh         (stop everything and delete the demo HOME)
#
# Environment:
#   OCDEMO_DIR        Demo root (default /private/tmp/ocdemo). Keep it short: the path
#                     can appear in the OpenCode UI as ~/projects/<name>.
#   OCDEMO_MODEL      Model for every session (default openai/gpt-6.2-sol).
#   OCDEMO_PASS_ENV   Space-separated variable names passed into the demo server,
#                     for provider credentials (default "OPENAI_API_KEY").
#   OCDEMO_PROVIDERS  Optional JSON object written as "providers" in the demo
#                     opencode.jsonc, e.g. to point a provider at a proxy:
#                     '{"openai":{"settings":{"baseURL":"{env:MY_URL}/v1","apiKey":"{env:MY_KEY}"}}}'
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
HERE="$ROOT/scripts/demo"
DEMO="${OCDEMO_DIR:-/private/tmp/ocdemo}"
MODEL="${OCDEMO_MODEL:-openai/gpt-6.2-sol}"
PASS_ENV="${OCDEMO_PASS_ENV:-OPENAI_API_KEY}"
PROVIDERS="${OCDEMO_PROVIDERS:-{\}}"
SOCKET=ocdemo
H="$DEMO/home"

for cmd in tmux opencode go git python3; do
  command -v "$cmd" >/dev/null || { echo "setup: $cmd is required" >&2; exit 1; }
done
if tmux -L "$SOCKET" has-session 2>/dev/null; then
  echo "setup: a demo server is already running; run scripts/demo/teardown.sh first" >&2
  exit 1
fi

rm -rf "$DEMO"
mkdir -p "$DEMO/bin" "$H/.config/opencode" "$H/projects"

(cd "$ROOT" && go build -o "$DEMO/bin/tmux-opencode-status" ./cmd/tmux-opencode-status)

cat >"$H/.config/opencode/opencode.jsonc" <<EOF
{
  "\$schema": "https://opencode.ai/config.json",
  "model": "$MODEL",
  "default_agent": "build",
  "providers": $PROVIDERS,
  "permissions": [
    { "action": "shell", "resource": "*", "effect": "allow" },
    { "action": "shell", "resource": "go test *", "effect": "ask" },
    { "action": "shell", "resource": "npm *", "effect": "ask" },
  ],
}
EOF

# Pin the demo service to its own free port. Without this it can pick the same port as
# your real service and, bound to 127.0.0.1, capture your real clients' connections.
port="$(python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1])')"
cat >"$H/.config/opencode/service.json" <<EOF
{ "hostname": "127.0.0.1", "port": $port }
EOF

cat >"$H/.config/opencode/cli.json" <<'EOF'
{
  "$schema": "https://opencode.ai/v2/cli.json"
}
EOF

cat >"$H/.zshrc" <<'EOF'
PS1='%F{8}%1~%f $ '
EOF

cat >"$H/.tmux.conf" <<EOF
set -g default-terminal "tmux-256color"
set -g default-shell /bin/zsh
set -g escape-time 0
set -g mouse on
set -g window-size smallest
set -g set-titles off
set -g automatic-rename off
set -g allow-rename off
set -g status-style "bg=colour235,fg=colour250"
set -g status-left "#[bg=colour61,fg=colour255] #S #[default] "
set -g status-left-length 20
set -g status-right ""
set -g window-status-format " #I:#W "
set -g window-status-current-format "#[bg=colour238,fg=colour255] #I:#W "
set -g @opencode-status-binary "$DEMO/bin/tmux-opencode-status"
run-shell "$ROOT/tmux-opencode-status.tmux"
EOF

for p in api-server web-app cli-tool; do
  cp -R "$HERE/projects/$p" "$H/projects/$p"
  (
    cd "$H/projects/$p"
    git init -q -b main
    git -c user.name="Demo User" -c user.email="demo@example.com" add -A
    git -c user.name="Demo User" -c user.email="demo@example.com" commit -q -m "Initial commit"
  )
done

# Minimal environment: no personal shell config, hostname, or credentials beyond PASS_ENV.
path="$(dirname "$(command -v opencode)"):$(dirname "$(command -v tmux)"):$(dirname "$(command -v go)"):/usr/bin:/bin:/usr/sbin:/sbin"
envs=(HOME="$H" PATH="$path" TERM=xterm-256color LANG=en_US.UTF-8 SHELL=/bin/zsh USER=demo LOGNAME=demo)
for v in $PASS_ENV; do
  [ -n "${!v:-}" ] && envs+=("$v=${!v}")
done

env -i "${envs[@]}" opencode service start >/dev/null
url="$(sed -n 's/.*"url": *"\([^"]*\)".*/\1/p' "$H/.local/state/opencode/service.json" 2>/dev/null)"
if [ "${url##*:}" != "$port" ]; then
  echo "setup: demo OpenCode service is not on its own port (got '$url', want $port); stopping" >&2
  env -i "${envs[@]}" opencode service stop >/dev/null 2>&1
  exit 1
fi

env -i "${envs[@]}" tmux -L "$SOCKET" -f "$H/.tmux.conf" \
  new-session -d -s demo -n api-server -x 150 -y 42 -c "$H/projects/api-server" opencode
for p in web-app cli-tool; do
  tmux -L "$SOCKET" new-window -d -t demo: -n "$p" -c "$H/projects/$p" opencode
done
tmux -L "$SOCKET" select-window -t demo:api-server

# Observer: a client attached from a second tmux server, so scenario.sh can read the
# sidebar. It is larger than the recording terminal; window-size smallest keeps the
# window at the recording terminal's size.
env -i "${envs[@]}" tmux -L ocview -f /dev/null new-session -d -x 220 -y 70 "tmux -L $SOCKET attach -t demo"
tmux -L ocview set -g status off

echo "Demo server is up. Attach with: tmux -L $SOCKET attach -t demo"
