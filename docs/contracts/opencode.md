# OpenCode integration contract

This document records the OpenCode and tmux behavior the plugin relies on, verified against **OpenCode 2.5.1** and tmux `next-3.9`, and the limits of that verification. It is not a compatibility guarantee for other versions or platforms.

Each claim names the compatibility-suite check that verifies it, for example `API-03`. The suite lives in [`test/compat/`](../../test/compat/) and runs with [`scripts/compat.sh`](../../scripts/compat.sh); see [Rechecking a release](#rechecking-a-release).

## Verification baseline

- **Suite run:** `scripts/compat.sh --record 2.5.1` passed every check with the `opencode-darwin-arm64` release asset of v2.5.1 (verified against the digest GitHub records), tmux `next-3.9` (Homebrew HEAD `05109d9`) on macOS arm64, and the plugin at 0.5.0. A full run took 5 m 50 s.
- **Sandbox:** temporary home, XDG and runtime directories; a real OpenCode shared service on a free loopback port; real TUI clients in an isolated tmux server; real tmux clients of different sizes attached from a second isolated server; a loopback OpenAI-compatible mock provider. No real login, remote machine, or external model was used.
- **Regression fixtures:** [`testdata/opencode/`](../../testdata/opencode/) was recorded by the same run and de-identified; [`BASELINE`](../../testdata/opencode/BASELINE) names the version. `tabs.json` is a 2.4.4 recording of the same format.

The plugin only reads local state and uses GET requests. It never starts or restarts OpenCode, marks a session as viewed, or changes a session. Tests that generate writes must use a separate service and synthetic data. Do not record or publish credentials, real session IDs, user paths, prompts, or raw authorization headers.

## Discovering TUI clients

A pane hosts a TUI client when `pane_current_command` is `opencode` and `alternate_on` is `1`. Its directory identity is `pane_current_path`. Discovery uses one `tmux list-panes -a` call, deduplicates panes by ID, and does not parse argv. See [`IsTUIClient`](../../internal/contract/panes.go), [`tmuxsrc`](../../internal/tmuxsrc/tmux.go), and [ADR-0006](../adr/0006-identify-tui-by-alternate-screen.md). [`panes.json`](../../testdata/opencode/panes.json) records every case below.

- **Alternate screen** (`TUI-01`): `opencode`, `-c`, `-s <id>`, `--auto`, `--standalone`, `--print-logs`, `--prompt` and its `-p` alias, `.`, `<dir>`, a relative directory, a symlinked directory, `--server <url>`, and `--server <host:port>` entered the alternate screen. `mini`, `run`, `serve`, `acp`, `--wizard`, and the `auth login` and `session export` pickers stayed on the main screen. `--help`, `--version`, `--completions`, an invalid flag, a nonexistent directory, `auth logout`, `auth switch`, `mcp auth`, `models`, `stats`, `pair`, `service status`, `machine list`, `plugin list`, and `api` exited without entering it. The `session list` pager entered it with `opencode` as the foreground command and is an accepted false positive. `OTUI_USE_ALTERNATE_SCREEN=0` keeps a TUI on the main screen; the plugin does not detect such a client.
- **`--server`** (`TUI-01`): against a password-protected service, `opencode --server` exits with an error unless `OPENCODE_PASSWORD` is set. With it set, the TUI entered the alternate screen and was detected. `-p` and a bare `host:port` are new in 2.5; 2.4.4 rejects both.
- **Directory** (`TUI-01`): on macOS, tmux reads `pane_current_path` from the cwd of the tty's foreground process group leader, not the shell's cwd. It equaled `lsof`'s cwd of that process for every recorded pane, including no directory, `.`, a relative path with spaces, an absolute path, `opencode <symlink>`, and `cd <symlink> && opencode`.
- **Wake-up timing** (`TUI-06`): the TUI changes the terminal title only after entering the alternate screen; in ten launches every `pane-title-changed` hook saw `alternate_on=1`. The plugin uses titles only as a wake-up signal, never to identify TUIs.
- **Forced kill** (`E2E-06`): after `SIGKILL` of a TUI in an existing shell, the pane reports `zsh` while `alternate_on` can stay `1`; the plugin removed the client.

## Tab lists

The default `latest` channel stores tabs at `${XDG_STATE_HOME:-~/.local/state}/opencode/latest/tui/tabs.json`. The TUI wrote this shape ([`tabs.json`](../../testdata/opencode/tabs.json)):

```json
{
  "global": {"tabs": [{"sessionID": "<id>", "title": "<fallback title>"}], "unread": {}},
  "cwd": {"/path/to/project": {"tabs": [], "unread": {}}}
}
```

- **Keys** (`TUI-02`): the TUI lists the sessions it opens under its physical working directory, which equals the pane's `pane_current_path` even when it was started through a symlink. Cwd mode uses an exact key match; global mode reads `global.tabs` (`TUI-04`: with `tabs.scope` set to `global` in `cli.json`, the TUI wrote the global list instead of the cwd list). The plugin preserves source tab order and does not infer a client's tab scope or merge the lists.
- **Changes** (`TUI-03`, `E2E-03`): opening a session adds a tab, `<leader>w` removes it, and deleting a session removes its tab; each reached the sidebar within the targets below. A TUI on its home screen shows as a directory group with no tabs. Switching `@opencode-status-mode` takes effect without restarting the plugin or the TUI.
- The API session title takes precedence over the stored title (`E2E-01`, rename). Unread status comes from the session API, not the `unread` objects. A missing file or directory entry is distinct from an unreadable or incompatible file; the plugin preserves the last available list on read errors.

## Service discovery and authentication

The shared service stores `id`, `password`, `pid`, `url`, and `version` in `${XDG_STATE_HOME:-~/.local/state}/opencode/service.json` with mode `0600` (`API-01`). `ocsrc.Dial` authenticates with HTTP Basic (username `opencode`, discovery-file password) and matches the `pid` and `version` returned by `GET /api/info` (`API-02`). Missing credentials, Bearer authentication, a blank or wrong username, and a wrong password return 401; `/openapi.json` requires authentication (`API-03`).

Read the discovery file again on reconnect; do not cache the identity or credentials across service restarts. After `opencode service restart` the service has a new `pid`, and the plugin reconnected without starting the service itself (`E2E-08`). When the service stopped, a running TUI replaced it with a new process, and the plugin followed the rewritten discovery file (`E2E-09`). The plugin rewrites a discovery URL with host `0.0.0.0` to `127.0.0.1`; the end-to-end tests in `cmd/tmux-opencode-status` serve such a URL.

## GET API and tab status

| Purpose | Endpoint and contract |
| --- | --- |
| Service identity | `/api/info`: verify `pid` and `version` against discovery (`API-02`). |
| Tab session | `/api/session/{id}`: read `data`, including `id`, `parentID`, `title`, `outcome`, and `time.idle` / `time.viewed`. A missing session returns `404 SessionNotFoundError` (`API-04`). |
| Descendants | `/api/session?parentID={id}&limit={n}&cursor={cursor}`: read `data` and `cursor.next`. The last nonempty page still carries `next`; follow it to the empty page, which has none. The default limit is 50; `limit=0` returns 400 (`API-05`). |
| Running sessions | `/api/session/active`: `data` maps active session IDs to `{"type":"running"}`. Absence from this map means not running (`API-06`). |
| Pending approvals and questions | `/api/session/{id}/permission` and `/api/session/{id}/form`: use per-session results across the family (`API-07`). |

[`DiscoverFamily`](../../internal/contract/discover.go) walks descendants at every depth, not ancestors or siblings, with any page size (`SCN-05`, a 53-member family in `API-05`). A failed read is incomplete data, not an empty result or proof of idle status. A plugin started mid-flight showed pending approvals that already existed on a second-page child of a 53-member family and on a great-grandchild (`E2E-07`).

[`TabStatus`](../../internal/contract/status.go) applies this priority: **waiting for approval → waiting for an answer → running → failed unread → finished unread → idle**. The first three use the whole session family; unread uses only the tab's own session. It is unread when `time.idle` exists and `time.viewed` is absent or older. Failed runs are distinct from finished runs: success and user interruption both become finished unread. A new active run takes priority over the previous `outcome` and `idle`.

- **Scenario** (`SCN-01`, `SCN-02`): a grandchild's pending permission, a child's pending form, provider failure, running, success, marking viewed, and user interruption give the expected tab status at every step, both from REST snapshots and from the event stream alone.
- **Live sidebar** (`E2E-01`): the same transitions, plus a descendant run and a rename, reached the sidebar. Each time a child finishes, OpenCode sends its last reply to the parent and wakes it, so the tab's own session runs too.
- **Automatic mark as viewed** (`TUI-05`): a TUI marks the session it is displaying as viewed once it has focus, from a terminal focus-in sequence (`ESC [ I`) or a key that reaches it. An unfocused TUI leaves a finished run unread.
- **Deleted session** (`SCN-04`, `E2E-02`): the session reads as missing rather than idle; the sidebar dropped the row when the TUI removed the tab from its list.

## SSE and reconnects

`GET /api/event` accepts repeated `types` parameters. Use the [plugin's allowlist](../../internal/ocsrc/ocsrc.go); unknown types return 400. The stream begins with `server.connected` and an immediate `: heartbeat` comment (`API-08`), then sends heartbeats every 15 seconds (`API-09`). Heartbeats are not data events. Reconnecting with `Last-Event-ID` does not replay events published while disconnected (`API-10`).

- After `server.connected`, rebuild the tracked session families and refresh active sessions, permissions, and forms. Do not present stale state as current or overwrite events received during the refresh with older snapshot state.
- Execution events identify the session through `data.sessionID` (`API-11`). A finished run's event `created` equals REST `time.idle`; `session.viewed.data.idle` equals REST `time.viewed` (`SCN-03`).
- Do not rely on `session.status` or `session.idle`. Background jobs and queued prompts are not covered by the plugin's running-state check.
- `SIGTERM` to the service ends the stream; the pending run resumed after a TUI replaced the service and then succeeded (`E2E-09`). If a `session.execution.interrupted` event with `reason: shutdown` arrives, the plugin resyncs instead of treating it as a user interruption.

## Sidebar behavior and timing

The plugin sets `side-status`, `side-status-width`, and a `side-status-format` that draws the published layout (`SS-01`), and binds `MouseDown1SideStatus` for click-to-jump (`SS-02`); stopping restores tmux's defaults (`SS-05`). Each attached client drew the same published layout, with the summary on the first row (`SS-03`); a 6-row client lost the bottom rows while its summary still counted the hidden tabs ([ADR-0003](../adr/0003-single-layout.md)). Clicking a group jumped the client to its TUI pane in another session, and clicking a non-group row did nothing (`SS-04`).

| Situation | Check | Target | Measured |
| --- | --- | --- | --- |
| Status changes (permission, form, run start, failure, interruption, viewed, rename) | `E2E-01` | 1 s | 0.09–0.15 s over 13 |
| One change on three attached clients | `E2E-04` | 1 s | 0.11–0.12 s |
| Tab added, tab closed, deleted session removed, mode switch | `E2E-02`, `E2E-03` | 1 s | 0.12–0.29 s |
| TUI start in an existing shell, terminal titles on (from the alternate screen) | `E2E-05` | 1 s | 0.15–0.23 s over 11 |
| TUI exit in an existing shell, terminal titles on (from leaving the alternate screen) | `E2E-05` | 1 s | 0.12–0.15 s over 11 |
| TUI start or exit with titles off (`allow-set-title off`) | `SL-02` | 10 s | 1.49–3.82 s |
| Pane killed | `E2E-06` | 10 s | 0.16 s |
| TUI killed with `SIGKILL`, shell left on the alternate screen | `E2E-06` | 10 s | 1.60 s |
| Plugin started with existing approvals | `E2E-07` | 5 s | 0.26 s |
| Reconnect after `opencode service restart` | `E2E-08` | 10 s | 3.20 s |
| Service `SIGTERM` to the unknown state | `E2E-09` | 5 s | 0.12 s |
| Silent stream (`SIGSTOP` of the service) to the unknown state | `SL-01` | 50 s | 45.0 s |
| Recovery after `SIGCONT` | `SL-01` | 10 s | 3.02 s |

The silence timeout counts 45 s from the last data and heartbeats arrive every 15 s, so the silent-stream time falls between 30 and 45 s; the target adds 5 s to react. While idle for 60 s, the daemon made only read-only tmux calls and used well under 1 s of CPU (`E2E-10`).

## Rechecking a release

When OpenCode or tmux releases a new version, run the compatibility suite. It downloads the requested OpenCode release into a temporary sandbox, uses the local tmux, runs every check in order, removes the sandbox, and writes a report to `test/compat/out/` (ignored by git).

```sh
scripts/compat.sh 2.6.0            # check a new OpenCode release (default: testdata/opencode/BASELINE)
scripts/compat.sh --short 2.6.0    # skip the slow checks (about 2.5 min instead of 6)
scripts/compat.sh --all 2.6.0      # also run the regular tests first
TOS_OPENCODE_BIN=/path/to/opencode scripts/compat.sh   # check a local binary
TOS_TMUX_BIN=/path/to/tmux scripts/compat.sh           # check another tmux build
```

Do not run other heavy work at the same time: the suite measures latency. Each check ends as **PASS**, **FAIL** (the behavior the plugin relies on broke), **HARNESS ERROR** (the suite could not drive OpenCode or tmux, for example a changed keybinding or configuration format; the contract was not evaluated), or **SKIP** (short mode).

1. **All PASS:** run `scripts/compat.sh --record <version>`. It rewrites the fixtures and `BASELINE` from the run and checks them with the contract tests. Update the version, baseline, and timing table in this document, then commit.
2. **FAIL:** read the report's expected and actual values, then look into the OpenCode or tmux source to find the cause. Fix the plugin, release it, and rerun the suite.
3. **HARNESS ERROR:** fix the suite (for example the mock provider configuration or a TUI keybinding) and rerun.

The sandbox gives the service a free port and binds it to `127.0.0.1`, so it never collides with a user's service on the channel's default port (`latest` uses 49374). Sessions created through the API have no permission rules, so the suite creates them with `{"action": "*", "resource": "*", "effect": "ask"}` to get pending requests. A session's first run also asks the model for a title; the mock provider rejects title requests so the recorded event stream keeps its numbering.

Not covered by the suite: platforms other than macOS; tmux builds other than the local one; external editors opened from the TUI (whether the pane stays a TUI client depends on the editor using the alternate screen); `tabs.mode=off` and its `HERDR_ENV` / `HC_TERMINAL_ID` overrides; a discovery URL with host `0.0.0.0` from a real service; the `auth logout`, `auth switch`, and `mcp auth` pickers with saved credentials or MCP servers (they exit in the empty sandbox); `machine` subcommands with machines enabled; remote and paired machines; and real model providers.
