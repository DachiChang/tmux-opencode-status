# OpenCode integration contract

This document records the OpenCode behavior the plugin relies on, verified against **OpenCode 2.4.4**, and the limits of that verification. It is not a compatibility guarantee for other OpenCode versions or platforms.

## Verification baseline

- **Live:** Homebrew `opencode-v2` 2.4.4 on macOS arm64, tmux `next-3.9`, and the plugin built from commit `359aff4` (0.5.0). The checks used isolated tmux servers, temporary home and XDG directories, a real OpenCode shared service bound to loopback, real TUI clients, and a local OpenAI-compatible mock provider. Real tmux clients of different sizes were attached through panes of a second isolated tmux server. No real login, remote machine connection, or external model was used.
- **Real service, read-only:** a 0.5.0 daemon in daily use stayed connected to a real 2.4.4 shared service whose discovery URL uses host `0.0.0.0`, tracking 19 tabs across 7 TUI clients.
- **Source:** [OpenCode v2.4.4 source](https://github.com/anomalyco/opencode/tree/v2.4.4) and its [tagged OpenAPI schema](https://github.com/anomalyco/opencode/blob/v2.4.4/packages/protocol/openapi.json). After resolving references, the live schema matched the tagged schema for every endpoint the plugin reads; the only differences were where parameter descriptions are placed.
- **Regression fixtures:** [`testdata/opencode/`](../../testdata/opencode/) was recorded from the same sandbox and de-identified.

The plugin only reads local state and uses GET requests. It never starts or restarts OpenCode, marks a session as viewed, or changes a session. Tests that generate writes must use a separate service and synthetic data. Do not record or publish credentials, real session IDs, user paths, prompts, or raw authorization headers.

## Discovering TUI clients

A pane hosts a TUI client when `pane_current_command` is `opencode` and `alternate_on` is `1`. Its directory identity is `pane_current_path`. Discovery uses one `tmux list-panes -a` call, deduplicates panes by ID, and does not parse argv. See [`IsTUIClient`](../../internal/contract/panes.go), [`tmuxsrc`](../../internal/tmuxsrc/tmux.go), and [ADR-0006](../adr/0006-identify-tui-by-alternate-screen.md). [`panes.json`](../../testdata/opencode/panes.json) records every case below.

- **Alternate screen:** `opencode`, `-c`, `-s <id>`, `--auto`, `--standalone`, `--print-logs`, `--prompt`, `.`, `<dir>`, a relative directory, a symlinked directory, and `--server <url>` entered the alternate screen. `mini`, `run`, `serve`, `acp`, `--wizard`, and the `auth login` and `session export` pickers stayed on the main screen. `--help`, `--version`, `--completions`, an invalid flag, a nonexistent directory, `auth logout`, `auth switch`, `mcp auth`, `models`, `stats`, `pair`, `service status`, `machine list`, `plugin list`, and `api` exited without entering it. The `session list` pager entered it with `opencode` as the foreground command and is an accepted false positive.
- **Source:** the main TUI calls `createCliRenderer` without `screenMode` (`packages/tui/src/app.tsx`), and OpenTUI 0.9.12 defaults to `alternate-screen`. `OTUI_USE_ALTERNATE_SCREEN=0` keeps a TUI on the main screen; the plugin does not detect such a client. The update preflight renders in `split-footer` mode before the TUI starts and hands off no renderer.
- **`--server`:** against a password-protected service, `opencode --server <url>` exits with an error unless `OPENCODE_PASSWORD` is set. With it set, the TUI entered the alternate screen and was detected.
- **Directory:** on macOS, tmux reads `pane_current_path` from the cwd of the tty's foreground process group leader (`osdep_get_cwd` in `osdep-darwin.c`), not the shell's cwd. It equaled `lsof`'s cwd of that process for every recorded pane, including no directory, `.`, a relative path with spaces, an absolute path, `opencode <symlink>`, and `cd <symlink> && opencode`.
- **Symlinks:** the cwd tab-list key is `process.cwd()` captured at TUI startup (`app.tsx`, `context/session-tabs.tsx`). A positional directory is applied with `process.chdir` (`commands/handlers/default.ts`). Both the key and `pane_current_path` are the physical path, so clients opened through a symlink match the physical directory's tabs.
- **External editor:** with `$EDITOR` (`nvim`) open from the TUI, the editor ran in the TUI's foreground process group and the pane still reported `opencode` with `alternate_on=1`.
- **Timing:** the TUI sets its title after entering the alternate screen. In ten launches in an existing shell, every `pane-title-changed` hook saw `alternate_on=1`. On exit, title hooks fired around leaving the alternate screen. The plugin uses titles only as a wake-up signal, never to identify TUIs.
- **Forced kill:** after `SIGKILL` of a TUI in an existing shell, the pane reported `zsh` while `alternate_on` stayed `1`; the plugin removed the client.

## Tab lists

The default `latest` channel stores tabs at `${XDG_STATE_HOME:-~/.local/state}/opencode/latest/tui/tabs.json`. The TUI wrote this shape ([`tabs.json`](../../testdata/opencode/tabs.json)):

```json
{
  "global": {"tabs": [{"sessionID": "<id>", "title": "<fallback title>"}], "unread": {}},
  "cwd": {"/path/to/project": {"tabs": [], "unread": {}}}
}
```

- The plugin preserves source tab order. Cwd mode uses an exact key match against the TUI pane's `pane_current_path`; global mode reads `global.tabs` while a TUI is running. It does not infer a client's tab scope or merge the lists. Changing `@opencode-status-mode`, and changing the TUI's `tabs.scope` in `cli.json`, both took effect without restarting the plugin or the TUI.
- The API session title takes precedence over the stored title: after a rename through the API, the sidebar showed the new title while `tabs.json` still held the old one. The `unread` objects stay empty (the source keeps them for rollback compatibility); unread status comes from the session API.
- A TUI on its home screen does not create a cwd entry; one that opens a session does. With `tabs.mode=off`, or in `auto` mode with `HERDR_ENV=1` (or `HC_TERMINAL_ID`), the TUI never registers tabs, and the sidebar shows the directory group with no tabs. A missing file or missing directory entry is distinct from an unreadable or incompatible file. The plugin preserves the last available list on read errors.
- The TUI replaces the file through a temporary file and rename: closing a tab changed the inode. Watch the containing directory, not a single inode. Switching tabs did not write the file. Deleting a session removed its tab from the file.

## Service discovery and authentication

The shared service stores `id`, `password`, `pid`, `url`, and `version` in `${XDG_STATE_HOME:-~/.local/state}/opencode/service.json` with mode `0600`. `ocsrc.Dial` authenticates with HTTP Basic (username `opencode`, discovery-file password) and matches the `pid` and `version` returned by `GET /api/info`. Missing credentials, Bearer authentication, a blank or wrong username, and a wrong password returned 401. `/openapi.json` required authentication; `/doc` did not.

Read the discovery file again on reconnect; do not cache the identity or credentials across service restarts. `opencode service restart` wrote a new `pid` and kept the password; the plugin reconnected without starting the service itself. When the service stopped responding, a TUI replaced it with a new process, and the plugin followed the rewritten discovery file. The plugin rewrites a discovery URL with host `0.0.0.0` to `127.0.0.1`; a daily-use daemon connected this way.

## GET API and tab status

| Purpose | Endpoint and contract |
| --- | --- |
| Service identity | `/api/info`: verify `pid` and `version` against discovery. |
| Tab session | `/api/session/{id}`: read `data`, including `id`, `parentID`, `title`, `outcome`, and `time.idle` / `time.viewed`. A missing session returns `404 SessionNotFoundError`. |
| Descendants | `/api/session?parentID={id}&limit={n}&cursor={cursor}`: read `data` and `cursor.next`. The last nonempty page still carries `next`; follow it to the empty page, which has none. The default limit is 50; `limit=0` returns 400. |
| Running sessions | `/api/session/active`: `data` maps active session IDs to `{"type":"running"}`. Absence from this map means not running; `time.busy` is not an active flag. |
| Pending approvals and questions | `/api/session/{id}/permission` and `/api/session/{id}/form`: use per-session results across the family. `/api/permission/request` and `/api/form` are location-scoped; without `location[directory]` they use the service's default location and omitted requests from other directories. |

[`DiscoverFamily`](../../internal/contract/discover.go) walks descendants at every depth, not ancestors or siblings. A failed read is incomplete data, not an empty result or proof of idle status. Live discovery walked a 52-member family whose pending permission was on the second page, and a plugin started mid-flight showed a pending permission that already existed on a great-grandchild.

[`TabStatus`](../../internal/contract/status.go) applies this priority: **waiting for approval → waiting for an answer → running → failed unread → finished unread → idle**. The first three use the whole session family; unread uses only the tab's own session. It is unread when `time.idle` exists and `time.viewed` is absent or older. Failed runs are distinct from finished runs: success and user interruption both become finished unread. A new active run takes priority over the previous `outcome` and `idle`.

- **Live coverage:** a grandchild's pending permission, a child's pending form, a descendant created after tracking began, running, success, provider failure, user interruption, and marking a run viewed. Pending permission requests disappeared after a service restart, and the plugin reconciled from fresh reads.
- **Automatic mark as viewed:** a TUI marks the session it is displaying as viewed once the TUI has focus (`context/session-tabs.tsx`). Focus came from a key that reached the TUI's keyboard handler or from a terminal focus-in sequence (`ESC [ I`); an arrow key consumed by the composer did not count. The sidebar then turned the tab idle. A focused TUI displaying a session acknowledges a finished run immediately, so that tab does not stay unread.
- **Deleted session:** the sidebar showed the missing-session state, then dropped the row when the TUI removed the tab from its list.

## SSE and reconnects

`GET /api/event` accepts repeated `types` parameters. Use the [plugin's allowlist](../../internal/ocsrc/ocsrc.go); unknown types return 400. The stream begins with `server.connected` and an immediate `: heartbeat` comment, then sends heartbeats every 15 seconds. Heartbeats are not data events. `server.connected` carries `data.stream`, a random stream ID the plugin ignores. Reconnecting with `Last-Event-ID` did not replay events published while disconnected.

- After `server.connected`, rebuild the tracked session families and refresh active sessions, permissions, and forms. Do not present stale state as current or overwrite events received during the refresh with older snapshot state.
- Execution events identify the session through `data.sessionID`. A finished run's event `created` equals REST `time.idle`; `session.viewed.data.idle` equals REST `time.viewed`. The failure payload includes `type`, `message`, `status`, and `response`; the plugin does not need the error body.
- Do not rely on `session.status` or `session.idle`: subscribing to only those types during a run delivered nothing but `server.connected`. Background jobs and queued prompts are not covered by the plugin's running-state check.
- `SIGTERM` to the service disconnected the stream without a `session.execution.interrupted` event with `reason: shutdown`. The pending run resumed after a TUI restarted the service and then succeeded. If such an event arrives, the plugin resyncs instead of treating it as a user interruption.

## Sidebar behavior and timing

Each attached client drew the start of the same published layout, with the summary on the first row; a 6-row client lost the bottom rows while its summary still counted the hidden tabs ([ADR-0003](../adr/0003-single-layout.md)). One change reached three attached clients of different sizes within 0.21 s.

| Situation | Target | Measured |
| --- | --- | --- |
| Status changes (permission, form, run start, failure, interruption, viewed, rename) | 1 s | 0.09–0.23 s |
| Tab added, tab closed, mode or scope switch | 1 s | 0.16–0.39 s |
| TUI start in an existing shell, terminal titles on | 1 s | 0.32–0.61 s over 11 launches |
| TUI exit in an existing shell, terminal titles on | 1 s | 0.10–0.13 s after leaving the alternate screen, over 10 exits |
| TUI start or exit with titles off (`allow-set-title off`) | 10 s | ≤ 5.1 s |
| Pane killed | 10 s | 0.13 s |
| TUI killed with `SIGKILL`, shell left on the alternate screen | 10 s | 2.4 s |
| Silent stream (`SIGSTOP` of the service) | 45 s | 41.9 s from the signal to the unknown state |
| Service `SIGTERM` | — | 0.13 s to the unknown state |

While idle for 60 s, the daemon wrote no sidebar options and used 0.09 s of CPU.

## Rechecking a release

On macOS, run `go test -count=1 ./...` for plugin regression coverage. Separately, verify the exact OpenCode binary version, start an isolated shared service and tmux server, and repeat the checks above: the command matrix, directory identity, cwd and global tabs, a paginated family, permission and form priority, unread and execution transitions, automatic mark as viewed, SSE silence and reconnect, attached clients, and timing. Use a loopback mock provider for execution scenarios. Never probe write operations against a user's service.

- **Port:** the default service port is fixed per channel (`latest` uses 49374). A sandbox service on that port can bind `127.0.0.1` next to a user's `0.0.0.0` service and capture its loopback traffic. In the sandbox, run `opencode service set port <free port>` and `opencode service set hostname 127.0.0.1` before starting the service.
- **Permissions:** sessions created through the API have no permission rules, so a new permission request is allowed at once. Create sandbox sessions with `{"action": "*", "resource": "*", "effect": "ask"}` to get pending requests.
- **Tab fixtures:** set `OPENCODE_TUI_CHANNEL` to write a TUI's tabs to a separate `<channel>/tui/tabs.json` while it uses the same service.

For pane evidence, run `tmux -L <socket> list-panes -a -F '#{pane_id} #{pane_current_command} #{alternate_on} #{pane_current_path}'` against the isolated tmux server and compare `pane_current_path` with `lsof -a -p <pid> -d cwd` for the foreground process group leader. Record the event stream with the plugin's allowlist plus `session.inbox.enqueued` and `session.inbox.delivered`; this keeps the event numbering the regression tests use. Sanitize recorded scenario, stream, and bootstrap data with [`deidentify.py`](../../scripts/contract/deidentify.py), and de-identify `panes.json` and `tabs.json` the same way before replacing the fixtures.

Not verified: platforms other than macOS; tmux versions other than `next-3.9`; the `auth logout`, `auth switch`, and `mcp auth` pickers with saved credentials or MCP servers (they exited in the empty sandbox); `machine` subcommands with machines enabled; remote and paired machines; and real model providers.
