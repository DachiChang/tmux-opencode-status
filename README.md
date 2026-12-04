# tmux-opencode-status

English · [繁體中文](README.zh-TW.md)

See the status of your open OpenCode tabs in the tmux sidebar without switching panes.

![Demo: the OPENCODE sidebar tracks tabs in three projects, then prefix + A jumps to the tab waiting for an answer](docs/assets/demo.gif)

Each directory with a running OpenCode TUI gets its own group, and each open tab shows a single status:

| Symbol | Status |
| --- | --- |
| `●` | Running |
| `?` | Waiting for approval or an answer |
| `◆` | Finished, not read yet |
| `✗` | Failed, not read yet |
| `·` | Idle |
| `!` | Unknown: OpenCode data is unavailable |

## Quick install

**Requirements:** macOS (Apple Silicon or Intel), tmux 3.9 with `side-status` support, and TPM. Use OpenCode's `latest` channel with the default state directory and local shared background service. Go is not required.

Add this line to `~/.tmux.conf` before TPM's initialization line:

```tmux
set -g @plugin 'DachiChang/tmux-opencode-status'
```

Run `tmux source-file ~/.tmux.conf`, then press your tmux prefix (`Ctrl-b` by default), followed by uppercase `I`. On first load, look for the `OPENCODE` sidebar on the left. If it doesn't appear, see [Troubleshooting](docs/guide.md#troubleshooting).

The plugin defaults to `cwd` mode. If OpenCode uses global scope, see [Configuring the mode](docs/guide.md#configuring-the-mode).

## Basic controls

- **Mouse:** With tmux's `mouse` option on, click any row in a directory group to jump to that group's OpenCode pane.
- **Keyboard:** Press `prefix + A`, then press a letter shown in the sidebar.

The plugin overrides `MouseDown1SideStatus` and the existing prefix binding for the trigger key. If you have custom bindings, see [Jumping and key bindings](docs/guide.md#jumping-and-key-bindings).

## Screenshots

| Status at a glance | Jump mode | Jump target |
| --- | --- | --- |
| ![Sidebar with tabs waiting for approval, waiting for an answer, and finished unread](docs/assets/sidebar-overview.png) | ![Jump labels a, b, and c next to each directory group](docs/assets/jump-mode.png) | ![The web-app pane after jumping, showing OpenCode's pending question](docs/assets/jump-target.png) |
| Approve `go test` here while another project waits for an answer and a third has finished in the background. | `prefix + A` labels every directory group with a letter. | Press `c` to land in the web-app pane, right at the pending question. |

## More information

[Theme colors](docs/guide.md#theme-colors) · [Troubleshooting](docs/guide.md#troubleshooting) · [Development and releases](docs/guide.md#development-and-releases)
