#!/usr/bin/env bash
# Stop the demo tmux server and the demo OpenCode service, then delete the demo HOME.
set -uo pipefail

DEMO="${OCDEMO_DIR:-/private/tmp/ocdemo}"
H="$DEMO/home"

tmux -L ocview kill-server 2>/dev/null
tmux -L ocdemo kill-server 2>/dev/null
if [ -d "$H" ]; then
  # env -i: never let inherited XDG_* variables point this at your real service.
  env -i HOME="$H" PATH="$PATH" opencode service stop >/dev/null 2>&1
fi
pkill -f "$DEMO/bin/tmux-opencode-status" 2>/dev/null
rm -rf "$DEMO"
echo "Demo environment removed."
