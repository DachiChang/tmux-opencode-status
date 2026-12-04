#!/usr/bin/env bash
# Drive the demo started by setup.sh. Real OpenCode TUIs receive real prompts, so
# timings vary; every step waits for the sidebar to reach the expected state.
#
#   scenario.sh prepare   Give each project one finished, read tab (run before recording).
#   scenario.sh play      The recorded part; start it right after vhs attaches.
#
# Story (sidebar order is api-server, cli-tool, web-app; jump labels a, b, c):
#   1. All groups idle.
#   2. A prompt is typed in the visible api-server tab: it runs (●), then asks to
#      run `go test` (? waiting for approval).
#   3. In the background, web-app opens a tab that asks a question (? waiting for an
#      answer), and cli-tool runs a task in a background tab (● → ◆ finished unread).
#   4. prefix + A shows jump labels; c jumps to web-app, where the question is answered.
set -euo pipefail

S=ocdemo
LOG="${OCDEMO_LOG:-/private/tmp/ocdemo/scenario.log}"
START=$(date +%s)

t() { tmux -L "$S" "$@"; }
log() { printf '%4ss %s\n' "$(($(date +%s) - START))" "$*" | tee -a "$LOG" >&2; }

# The recording client: any demo client other than the observer (whose tty is the ocview pane).
client() {
  local observer
  observer="$(tmux -L ocview display -p '#{pane_tty}')"
  t list-clients -F '#{client_tty} #{client_name}' | awk -v o="$observer" '$1 != o { print $2; exit }'
}

# Sidebar text as seen by the observer client (a client attached from setup.sh's separate
# ocview server, so the scenario can read the screen while vhs records).
sidebar() { tmux -L ocview capture-pane -p 2>/dev/null | cut -c1-35; }

wait_for() { # wait_for <seconds> <grep -E pattern> <description>
  local deadline=$(($(date +%s) + $1))
  until sidebar | grep -Eq -- "$2"; do
    if [ "$(date +%s)" -ge "$deadline" ]; then
      log "timeout: $3"
      sidebar >&2
      exit 1
    fi
    sleep 0.5
  done
  log "$3"
}

prompt() { # prompt <window> <text>: paste-like input for background windows
  t send-keys -t "demo:$1" -l "$2"
  sleep 0.3
  t send-keys -t "demo:$1" Enter
}

type_slowly() { # type_slowly <window> <text>: visible typing for the recorded window
  local s="$2" i
  for ((i = 0; i < ${#s}; i++)); do
    t send-keys -t "demo:$1" -l "${s:i:1}"
    sleep 0.035
  done
  sleep 0.6
  t send-keys -t "demo:$1" Enter
}

new_tab() { t send-keys -t "demo:$1" C-x n; sleep 1; }

rename_tab() { # rename_tab <window> <title>: replace the generated title of the current tab
  t send-keys -t "demo:$1" C-r
  sleep 1
  t send-keys -t "demo:$1" C-e C-u
  t send-keys -t "demo:$1" -l "$2"
  t send-keys -t "demo:$1" Enter
  sleep 1
}

prepare() {
  : >"$LOG"
  prompt api-server "Where is the user store implemented? Answer in one sentence."
  prompt web-app "How is the menu filtered? Answer in one sentence."
  prompt cli-tool "What does the --column flag do? Answer in one sentence."
  wait_for 120 '^  ●' "seed prompts running"
  until ! sidebar | grep -Eq '^  [●?◆]' && [ "$(sidebar | grep -Ec '^  · ')" -ge 3 ]; do sleep 1; done
  rename_tab api-server "Users API overview"
  rename_tab web-app "Menu search filter"
  rename_tab cli-tool "CSV column stats"
  log "prepared: every group has one idle tab"
  sidebar >&2
}

play() {
  until [ "$(t list-clients | wc -l)" -ge 2 ]; do sleep 0.2; done
  log "recording client attached"
  sleep 3

  type_slowly api-server "Add input validation to POST /users: require a non-empty name and a valid email, and respond 400 with a JSON error. Then run go test ./..."
  log "api-server prompt submitted"

  new_tab web-app
  prompt web-app "I want to add a dark mode. Before changing anything, use the question tool to ask whether I prefer following the system setting or a manual toggle."
  new_tab cli-tool
  prompt cli-tool "Add a --max option that also prints the maximum value. Keep the change minimal."
  sleep 2
  t send-keys -t demo:cli-tool M-Up # back to the first tab, so the new one finishes unread
  log "background prompts submitted"

  wait_for 120 '^ ▎web-app +\?1' "web-app waiting for an answer"
  wait_for 180 '◆ ' "cli-tool finished unread"
  wait_for 240 '^ ▎api-server +\?1' "api-server waiting for approval"
  sleep 4

  local c
  c="$(client)"
  t send-keys -K -c "$c" C-b A
  log "jump mode"
  sleep 2.5
  t send-keys -K -c "$c" c
  log "jumped to web-app"
  sleep 3
  t send-keys -t demo:web-app Enter
  log "question answered"
  wait_for 60 '^ ▎web-app +●' "web-app running again"
  sleep 5
  log "done"
}

case "${1:-}" in
  prepare) prepare ;;
  play) play ;;
  *) echo "usage: $0 prepare|play" >&2; exit 2 ;;
esac
