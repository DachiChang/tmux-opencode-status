package contract_test

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/DachiChang/tmux-opencode-status/internal/contract"
)

// Recorded pane facts (docs/contracts/opencode.md): a pane hosts a TUI client when its foreground command is opencode
// and it is on the alternate screen. mini, run, serve, the pickers, and commands that exit are excluded; the `session list`
// pager is an accepted false positive (ADR-0006), and OTUI_USE_ALTERNATE_SCREEN=0 keeps a TUI on the main screen, so it is
// not detected.
func TestRecordedTmuxPaneFacts(t *testing.T) {
	raw, err := os.ReadFile("../../testdata/opencode/panes.json")
	if err != nil {
		t.Fatal(err)
	}
	var panes []struct {
		contract.Pane
		ForegroundCwd string `json:"foregroundCwd"`
	}
	if err := json.Unmarshal(raw, &panes); err != nil {
		t.Fatal(err)
	}
	byName := map[string]contract.Pane{}
	for _, p := range panes {
		byName[p.Name] = p.Pane
	}

	t.Run("TUI client classification", func(t *testing.T) {
		cases := []struct {
			name string
			want bool
		}{
			{"tui", true},
			{"tui-c", true},
			{"tui-s", true},
			{"tui-auto", true},
			{"tui-standalone", true},
			{"tui-dot", true},
			{"tui-dir", true},
			{"tui-reldir", true},
			{"tui-symlink", true},
			{"tui-cd-symlink", true},
			{"tui-logs", true},
			{"tui-prompt", true},
			{"tui-prompt-short", true},
			{"tui-server", true},
			{"tui-server-host", true},
			{"tui-alt-off", false},
			{"mini", false},
			{"run", false},
			{"serve", false},
			{"acp", false},
			{"wizard", false},
			{"auth-login", false},
			{"auth-logout", false},
			{"auth-switch", false},
			{"mcp-auth", false},
			{"session-export", false},
			{"session-list", true},
			{"models", false},
			{"stats", false},
			{"pair", false},
			{"service-status", false},
			{"machine-list", false},
			{"plugin-list", false},
			{"api-info", false},
			{"help", false},
			{"version", false},
			{"completions", false},
			{"bogus", false},
			{"nodir", false},
			{"shell", false},
		}
		if len(cases) != len(panes) {
			t.Fatalf("cases cover %d panes, fixture has %d", len(cases), len(panes))
		}
		for _, c := range cases {
			t.Run(c.name, func(t *testing.T) {
				p, ok := byName[c.name]
				if !ok {
					t.Fatalf("fixture is missing pane %q", c.name)
				}
				if got := contract.IsTUIClient(p); got != c.want {
					t.Fatalf("IsTUIClient(%s) = %v, want %v (cmd=%q alt=%v)", c.name, got, c.want, p.PaneCurrentCommand, p.AlternateOn)
				}
			})
		}
	})

	// lsof independently recorded the foreground process's cwd, which tmux should report as pane_current_path.
	t.Run("directory identity", func(t *testing.T) {
		for _, p := range panes {
			if p.PaneCurrentPath == "" || p.PaneCurrentPath != p.ForegroundCwd {
				t.Errorf("%s: pane_current_path = %q, want a nonempty path matching the recorded foreground cwd %q", p.Name, p.PaneCurrentPath, p.ForegroundCwd)
			}
		}
	})
}

func TestIsTUIClientRequiresBothCommandAndAlternateScreen(t *testing.T) {
	cases := []struct {
		name string
		pane contract.Pane
		want bool
	}{
		{"opencode on the main screen (just launched, or a non-TUI command)", contract.Pane{PaneCurrentCommand: "opencode"}, false},
		{"shell left on the alternate screen after a killed TUI", contract.Pane{PaneCurrentCommand: "zsh", AlternateOn: true}, false},
		{"another full-screen program", contract.Pane{PaneCurrentCommand: "nvim", AlternateOn: true}, false},
		{"opencode on the alternate screen", contract.Pane{PaneCurrentCommand: "opencode", AlternateOn: true}, true},
	}
	for _, c := range cases {
		if got := contract.IsTUIClient(c.pane); got != c.want {
			t.Errorf("%s: IsTUIClient = %v, want %v", c.name, got, c.want)
		}
	}
}
