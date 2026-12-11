#!/usr/bin/env bash
# Run the compatibility suite (test/compat) against an OpenCode release and the local tmux.
#
# Usage: scripts/compat.sh [--all] [--short] [--record] [--keep] [<opencode-version>]
#   <opencode-version>  release to download and test (default: testdata/opencode/BASELINE)
#   --all     also run the regular tests (go test ./...) first
#   --short   skip the slow checks (silent stream, titles off, idle daemon, heartbeat interval)
#   --record  rewrite the regression fixtures and BASELINE from this run
#   --keep    keep the sandbox directory for debugging
# Environment: TOS_OPENCODE_BIN (test a local binary instead), TOS_TMUX_BIN (default: tmux on PATH).
# The report is written to test/compat/out/. Do not run other heavy work at the same time: the suite measures latency.
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

all=0
while [ $# -gt 0 ]; do
  case "$1" in
    --all) all=1 ;;
    --short) export TOS_COMPAT_SHORT=1 ;;
    --record) export TOS_COMPAT_RECORD=1 ;;
    --keep) export TOS_COMPAT_KEEP=1 ;;
    -h | --help) sed -n '2,12p' "$0"; exit 0 ;;
    -*) echo "compat: unknown option $1" >&2; exit 2 ;;
    *) export TOS_OPENCODE_VERSION="${1#v}" ;;
  esac
  shift
done

if [ "$all" = 1 ]; then
  go test -count=1 -p 1 -timeout 30m ./...
fi
go test -tags compat -count=1 -p 1 -timeout 30m ./test/compat/
