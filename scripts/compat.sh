#!/usr/bin/env bash
# Check that the plugin works with an OpenCode release and the local tmux (test/compat).
#
# Usage: scripts/compat.sh [<opencode-version>]   (default: testdata/opencode/BASELINE)
#
# The release binary is kept at the repository root as opencode-<version> and reused; the script asks whether to
# delete it afterwards. When every check passes, testdata/opencode/ holds the new fixtures and BASELINE: review
# `git diff` and commit. Do not run other heavy work at the same time: the suite measures latency.
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

case "${1:-}" in
  -h | --help) sed -n '2,8p' "$0"; exit 0 ;;
  -*) echo "compat: unknown option $1" >&2; exit 2 ;;
esac
version="${1:-$(tr -d '[:space:]' < testdata/opencode/BASELINE)}"
version="${version#v}"

status=0
# Run in the package directory: go test then prints the summary even when every check passes.
(cd test/compat && TOS_OPENCODE_VERSION="$version" go test -tags compat -count=1 -timeout 30m) || status=$?

bin="opencode-$version"
if [ -f "$bin" ] && [ -t 0 ]; then
  read -r -p "Delete $bin? [y/N] " answer
  case "$answer" in
    [yY]*) rm -f "$bin" && echo "Deleted $bin" ;;
    *) echo "Kept $bin for the next run" ;;
  esac
fi
exit "$status"
