#!/usr/bin/env bash
# Cut the README GIF and screenshots from the raw recording (record.tape output).
#
# Real model runs make every recording's timing different, so the cut points are
# parameters. Find them by stepping through raw.mp4 (scenario.log has approximate
# times; the recording starts a few seconds after "recording client attached"):
#   SUBMIT   the api-server prompt is submitted        (typing before it plays at 1.5x)
#   SETTLED  all states are visible: ?, ?, ◆            (the stretch before it plays at 3x)
#   END      web-app is running again after the answer (the rest plays at 1x)
#   SHOT_*   frames for the screenshots
# Defaults match the recording used for the current README assets.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
RAW="${RAW:-/private/tmp/ocdemo/raw.mp4}"
OUT="$ROOT/docs/assets"
SUBMIT="${SUBMIT:-9}"
SETTLED="${SETTLED:-36}"
END="${END:-49}"
SHOT_OVERVIEW="${SHOT_OVERVIEW:-36}"
SHOT_JUMP="${SHOT_JUMP:-38}"
SHOT_QUESTION="${SHOT_QUESTION:-40}"
WIDTH="${WIDTH:-1200}"
FPS="${FPS:-12}"

command -v ffmpeg >/dev/null || { echo "make-assets: ffmpeg is required" >&2; exit 1; }
mkdir -p "$OUT"

shot() { ffmpeg -loglevel error -y -ss "$1" -i "$RAW" -frames:v 1 "$OUT/$2"; }
shot "$SHOT_OVERVIEW" sidebar-overview.png
shot "$SHOT_JUMP" jump-mode.png
shot "$SHOT_QUESTION" jump-target.png

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

graph="[0:v]trim=0:${SUBMIT},setpts=(PTS-STARTPTS)/1.5,tpad=start_duration=1.5:start_mode=clone[a];"
graph+="[0:v]trim=${SUBMIT}:${SETTLED},setpts=(PTS-STARTPTS)/3[b];"
graph+="[0:v]trim=${SETTLED}:${END},setpts=PTS-STARTPTS,tpad=stop_duration=1.5:stop_mode=clone[c];"
graph+="[a][b][c]concat=n=3,fps=${FPS},scale=${WIDTH}:-1:flags=lanczos,split[x][y];"
graph+="[x]palettegen=stats_mode=diff:max_colors=128[p];[y][p]paletteuse=dither=none:diff_mode=rectangle"
ffmpeg -loglevel error -y -i "$RAW" -filter_complex "$graph" "$work/demo.gif"

if command -v gifsicle >/dev/null; then
  gifsicle -O3 --lossy=30 "$work/demo.gif" -o "$OUT/demo.gif"
else
  cp "$work/demo.gif" "$OUT/demo.gif"
fi
ls -lh "$OUT"
