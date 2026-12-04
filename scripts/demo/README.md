# README demo assets

These scripts produce `docs/assets/demo.gif` and the README screenshots using real OpenCode TUIs on an isolated tmux server. They don't touch your tmux server, your OpenCode config, or your OpenCode sessions, and the output shows no personal names, hostnames, or paths.

Requirements: tmux 3.9, OpenCode, Go, Python 3, [VHS](https://github.com/charmbracelet/vhs), ffmpeg, and optionally gifsicle. Running the scenario sends real prompts to the configured model.

```sh
# Provider credentials: list the variables to pass through, and optionally a providers block.
export OCDEMO_PASS_ENV="OPENAI_API_KEY"

scripts/demo/setup.sh              # isolated tmux server "ocdemo" + its own OpenCode service
scripts/demo/scenario.sh prepare   # one finished, renamed tab per project
vhs scripts/demo/record.tape & scripts/demo/scenario.sh play; wait
scripts/demo/make-assets.sh        # set SUBMIT, SETTLED, END, and SHOT_* for the new recording
scripts/demo/teardown.sh           # also deletes /private/tmp/ocdemo, including raw.mp4
```

Model output and timing vary between runs, so check `raw.mp4` and `/private/tmp/ocdemo/scenario.log` and choose new cut points before running `make-assets.sh`. See the comments at the top of each script for details.

`setup.sh` pins the demo OpenCode service to its own port. Otherwise, it can bind the same port as your real service on `127.0.0.1` and take over your real clients' connections.
