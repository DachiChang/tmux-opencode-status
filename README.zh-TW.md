# tmux-opencode-status

[English](README.md) · 繁體中文

在 tmux 側欄查看 OpenCode 的 tab 狀態，不必逐一切換 pane。

![示範：OPENCODE 側欄追蹤三個專案的 tab，再用 prefix + A 跳到等待回答的 tab](docs/assets/demo.gif)

每個有 OpenCode TUI 在執行的目錄各自成為一個群組，每個開啟的 tab 顯示一種狀態：

| 符號 | 狀態 |
| --- | --- |
| `●` | 執行中 |
| `?` | 等待核准或等待回答 |
| `◆` | 已結束、尚未讀取 |
| `✗` | 失敗、尚未讀取 |
| `·` | 閒置 |
| `!` | 狀態未知：無法取得 OpenCode 資料 |

## 快速安裝

**需求：** macOS（Apple Silicon 或 Intel）、支援 `side-status` 的 tmux 3.9，以及已安裝的 TPM。OpenCode 須使用 `latest` channel、預設資料位置與本機共用背景服務。不用安裝 Go。

在 `~/.tmux.conf` 的 TPM 初始化指令之前加入：

```tmux
set -g @plugin 'DachiChang/tmux-opencode-status'
```

執行 `tmux source-file ~/.tmux.conf` 重載設定，再按 tmux 的 prefix（預設 `Ctrl-b`），接著按大寫 `I`。首次載入後，左側會出現 `OPENCODE` 側欄。沒看到的話，請看[故障排除](docs/guide.zh-TW.md#故障排除)。

插件預設使用 `cwd` 模式。如果 OpenCode 使用 global scope，請看[設定模式](docs/guide.zh-TW.md#設定模式)。

## 基本操作

- **滑鼠：** 開啟 tmux 的 `mouse` 選項後，點目錄群組中的任一列，就能跳到該群組的 OpenCode pane。
- **鍵盤：** 按 `prefix + A`，再按側欄上顯示的字母。

插件會覆寫 `MouseDown1SideStatus` 和觸發鍵原有的 prefix 綁定。如果你有自訂綁定，請先看[跳轉與按鍵綁定](docs/guide.zh-TW.md#跳轉與按鍵綁定)。

## 截圖

| 狀態一目了然 | 跳轉模式 | 跳轉目標 |
| --- | --- | --- |
| ![側欄同時顯示等待核准、等待回答與已結束未讀的 tab](docs/assets/sidebar-overview.png) | ![每個目錄群組旁出現跳轉字母 a、b、c](docs/assets/jump-mode.png) | ![跳轉後的 web-app pane，顯示 OpenCode 待回答的問題](docs/assets/jump-target.png) |
| 在這裡核准 `go test` 的同時，另一個專案在等你回答，第三個專案已在背景完成。 | 按 `prefix + A`，每個目錄群組都會標上字母。 | 按 `c` 直接跳到 web-app pane，停在待回答的問題上。 |

## 更多資訊

[配色](docs/guide.zh-TW.md#配色) · [故障排除](docs/guide.zh-TW.md#故障排除) · [開發與發布](docs/guide.zh-TW.md#開發與發布)
