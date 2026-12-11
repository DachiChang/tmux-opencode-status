//go:build compat

package compat

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/DachiChang/tmux-opencode-status/internal/contract"
)

// paneCase is one command of the pane matrix (testdata/opencode/panes.json).
type paneCase struct {
	name, line, display, dir string
	settle                   string // tui: wait for the alternate screen; exit: wait for the shell; stay: wait a fixed time
	want                     bool   // whether the plugin should treat the pane as a TUI client
	wantDir                  string // expected pane_current_path
}

// PaneFact is a recorded pane, as stored in panes.json.
type PaneFact struct {
	Name               string `json:"name"`
	Command            string `json:"command"`
	PaneCurrentCommand string `json:"paneCurrentCommand"`
	AlternateOn        bool   `json:"alternateOn"`
	PaneCurrentPath    string `json:"paneCurrentPath"`
	ForegroundCwd      string `json:"foregroundCwd"`
}

func (h *H) paneMatrix(sid, pwFile string, servePort int) []paneCase {
	proj, proj2, space := h.dir("proj"), h.dir("proj2"), h.dir("dir with space")
	d, _ := h.disc()
	pw := `export OPENCODE_PASSWORD="$(cat ` + pwFile + `)"; `
	tui := func(name, args, display, dir, wantDir string) paneCase {
		return paneCase{name, strings.TrimSpace("opencode " + args), display, dir, "tui", true, wantDir}
	}
	stay := func(name, args string) paneCase {
		return paneCase{name, "opencode " + args, "opencode " + args, proj, "stay", false, proj}
	}
	exit := func(name, args string) paneCase {
		return paneCase{name, "opencode " + args, "opencode " + args, proj, "exit", false, proj}
	}
	return []paneCase{
		tui("tui", "", "opencode", proj, proj),
		tui("tui-c", "-c", "opencode -c", proj, proj),
		tui("tui-s", "-s "+sid, "opencode -s <session>", proj, proj),
		tui("tui-auto", "--auto", "opencode --auto", proj, proj),
		tui("tui-standalone", "--standalone", "opencode --standalone", proj, proj),
		tui("tui-dot", ".", "opencode .", space, space),
		tui("tui-dir", proj2, "opencode /work/proj2", proj, proj2),
		tui("tui-reldir", "'dir with space'", "opencode 'dir with space'", h.work, space),
		tui("tui-symlink", "link", "opencode link", h.work, proj),
		{"tui-cd-symlink", "cd link && opencode", "cd link && opencode", h.work, "tui", true, proj},
		tui("tui-logs", "--print-logs", "opencode --print-logs", proj, proj),
		tui("tui-prompt", "--prompt hello", "opencode --prompt hello", proj, proj),
		tui("tui-prompt-short", "-p hello", "opencode -p hello", proj, proj),
		{"tui-server", pw + "opencode --server " + d.URL, "opencode --server <service url>", proj, "tui", true, proj},
		{"tui-server-host", pw + "opencode --server 127.0.0.1:" + strconv.Itoa(h.svcPort), "opencode --server <loopback host:port>", proj, "tui", true, proj},
		{"tui-alt-off", "OTUI_USE_ALTERNATE_SCREEN=0 opencode", "OTUI_USE_ALTERNATE_SCREEN=0 opencode", proj, "stay", false, proj},
		stay("mini", "mini"),
		stay("run", "run SLOW"),
		{"serve", "opencode serve --hostname 127.0.0.1 --port " + strconv.Itoa(servePort), "opencode serve --hostname 127.0.0.1 --port <port>", proj, "stay", false, proj},
		stay("acp", "acp"),
		stay("wizard", "--wizard"),
		stay("auth-login", "auth login"),
		exit("auth-logout", "auth logout"),
		exit("auth-switch", "auth switch"),
		exit("mcp-auth", "mcp auth"),
		stay("session-export", "session export"),
		{"session-list", "opencode session list", "opencode session list", proj, "stay", true, proj},
		exit("models", "models"),
		exit("stats", "stats"),
		exit("pair", "pair"),
		exit("service-status", "service status"),
		exit("machine-list", "machine list"),
		exit("plugin-list", "plugin list"),
		exit("api-info", "api GET /api/info"),
		exit("help", "--help"),
		exit("version", "--version"),
		exit("completions", "--completions zsh"),
		exit("bogus", "--bogus"),
		exit("nodir", "/nonexistent/dir"),
		{"shell", "true", "true", proj, "exit", false, proj},
	}
}

// tabsIn reads tabs.json with the plugin's parser and returns the session IDs listed for dir (cwd scope) or the
// global list when dir is "".
func (h *H) tabsIn(dir string) ([]string, error) {
	raw, err := os.ReadFile(h.tabsPath())
	if err != nil {
		return nil, err
	}
	f, err := contract.ParseTabs(raw)
	if err != nil {
		return nil, err
	}
	mode, key := contract.ModeCwd, dir
	if dir == "" {
		mode, key = contract.ModeGlobal, "/"
	}
	var ids []string
	for _, t := range f.Select(mode, key) {
		ids = append(ids, t.SessionID)
	}
	return ids, nil
}

func contains(ids []string, id string) bool {
	for _, x := range ids {
		if x == id {
			return true
		}
	}
	return false
}

// layerTUI (L4): which commands the plugin treats as TUI clients, their directory identity, and how the TUI keeps
// its tab list and acknowledges finished runs.
func (h *H) layerTUI(t *testing.T) {
	for _, d := range []string{"proj", "proj2", "dir with space"} {
		_ = os.MkdirAll(h.dir(d), 0o755)
	}
	_ = os.Symlink(h.dir("proj"), h.dir("link"))

	h.check(t, "TUI-01", "pane command matrix: TUI detection and directory identity", func(c *C) {
		sid, err := h.createSession("matrix", "", h.dir("proj"))
		if err != nil {
			c.Harnessf("%v", err)
		}
		d, _ := h.disc()
		pwFile := filepath.Join(h.root, "pw")
		if err := os.WriteFile(pwFile, []byte(d.Password), 0o600); err != nil {
			c.Harnessf("%v", err)
		}
		servePort, _ := freePort()
		cases := h.paneMatrix(sid, pwFile, servePort)
		facts := make([]PaneFact, len(cases))
		const batch = 8
		for start := 0; start < len(cases); start += batch {
			end := min(start+batch, len(cases))
			panes := make([]string, end-start)
			for i := start; i < end; i++ {
				p, err := h.window(cases[i].name, cases[i].dir)
				if err != nil {
					c.Harnessf("%s: %v", cases[i].name, err)
				}
				panes[i-start] = p
				h.typeLine(p, cases[i].line)
			}
			began := time.Now()
			for i := start; i < end; i++ {
				k, p := cases[i], panes[i-start]
				switch k.settle {
				case "tui":
					waitFor(20*time.Second, func() bool { return h.altOn(p) && h.paneCmd(p) == "opencode" })
					time.Sleep(500 * time.Millisecond)
				case "exit":
					waitFor(20*time.Second, func() bool { return h.paneCmd(p) == "zsh" })
				case "stay":
					if rest := 6*time.Second - time.Since(began); rest > 0 {
						time.Sleep(rest)
					}
				}
				f := strings.Split(h.tiq("display", "-p", "-t", p, "#{pane_current_command}\t#{alternate_on}\t#{pane_current_path}"), "\t")
				if len(f) != 3 {
					c.Harnessf("%s: cannot read the pane", k.name)
				}
				facts[i] = PaneFact{k.name, k.display, f[0], f[1] == "1", f[2], h.fgCwd(p)}
				pane := contract.Pane{PaneCurrentCommand: f[0], AlternateOn: f[1] == "1", PaneCurrentPath: f[2]}
				if got := contract.IsTUIClient(pane); got != k.want {
					c.Errorf("%s (%s): TUI client = %v, want %v (command %q, alternate_on %s); screen:\n%s",
						k.name, k.display, got, k.want, f[0], f[1], firstLines(h.capture(p), 6))
				}
				if f[2] != k.wantDir || f[2] != facts[i].ForegroundCwd {
					c.Errorf("%s: pane_current_path %q, foreground cwd %q, want %q", k.name, f[2], facts[i].ForegroundCwd, k.wantDir)
				}
			}
			for _, p := range panes {
				h.kill(p)
			}
		}
		h.interruptAll()
		h.clearPending(h.dir("proj"))
		if h.cfg.Record && !c.Failed() {
			if err := h.writePanes(facts); err != nil {
				c.Fatalf("write panes.json: %v", err)
			}
			c.Logf("wrote testdata/opencode/panes.json (%d panes)", len(facts))
		}
	})

	h.check(t, "TUI-02", "the TUI lists opened sessions under its physical working directory", func(c *C) {
		sid, _ := h.createSession("listed", "", h.dir("proj"))
		pane, err := h.startTUI("listed", h.dir("link"), "-s "+sid)
		if err != nil {
			c.Harnessf("%v", err)
		}
		defer h.kill(pane)
		key := h.panePath(pane)
		if key != h.dir("proj") {
			c.Errorf("pane_current_path through a symlink = %q, want the physical %q", key, h.dir("proj"))
		}
		if !waitFor(5*time.Second, func() bool { ids, _ := h.tabsIn(key); return contains(ids, sid) }) {
			raw, _ := os.ReadFile(h.tabsPath())
			c.Fatalf("the TUI did not list the session it displays under %q; tabs.json:\n%s", key, raw)
		}
	})

	h.check(t, "TUI-03", "opening, closing and deleting tabs update the list", func(c *C) {
		dir := h.dir("tabs")
		s1, _ := h.createSession("first", "", dir)
		pane, err := h.startTUI("tabs", dir, "-s "+s1)
		if err != nil {
			c.Harnessf("%v", err)
		}
		defer h.kill(pane)
		if !waitFor(5*time.Second, func() bool { ids, _ := h.tabsIn(dir); return contains(ids, s1) }) {
			c.Fatalf("the displayed session is not listed")
		}
		h.keys(pane, "C-x")
		time.Sleep(100 * time.Millisecond)
		h.keys(pane, "n")
		time.Sleep(700 * time.Millisecond)
		h.literal(pane, "hello tabs")
		time.Sleep(300 * time.Millisecond)
		h.keys(pane, "Enter")
		if !waitFor(8*time.Second, func() bool { ids, _ := h.tabsIn(dir); return len(ids) == 2 }) {
			ids, _ := h.tabsIn(dir)
			c.Harnessf("<leader>n and a prompt did not open a second tab (tabs: %v); screen:\n%s", ids, firstLines(h.capture(pane), 8))
		}
		h.keys(pane, "C-x")
		time.Sleep(100 * time.Millisecond)
		h.keys(pane, "w")
		if !waitFor(5*time.Second, func() bool { ids, _ := h.tabsIn(dir); return len(ids) == 1 }) {
			c.Harnessf("<leader>w did not close a tab")
		}
		if err := h.deleteSession(s1); err != nil {
			c.Harnessf("%v", err)
		}
		if !waitFor(5*time.Second, func() bool { ids, _ := h.tabsIn(dir); return !contains(ids, s1) }) {
			c.Errorf("a deleted session stays in the tab list (the sidebar would show it as missing forever)")
		}
	})

	h.check(t, "TUI-04", "global tab scope writes the global list", func(c *C) {
		dir := h.dir("scope")
		if err := os.WriteFile(h.cliConfigPath(), []byte(`{"tabs":{"scope":"global"}}`), 0o644); err != nil {
			c.Harnessf("%v", err)
		}
		defer os.Remove(h.cliConfigPath())
		sid, _ := h.createSession("global", "", dir)
		pane, err := h.startTUI("scope", dir, "-s "+sid)
		if err != nil {
			c.Harnessf("%v", err)
		}
		defer h.kill(pane)
		if !waitFor(5*time.Second, func() bool { ids, _ := h.tabsIn(""); return contains(ids, sid) }) {
			c.Errorf("with tabs.scope=global the session is not in the global list")
		}
		if ids, _ := h.tabsIn(dir); contains(ids, sid) {
			c.Errorf("with tabs.scope=global the session is also in the cwd list")
		}
	})

	h.check(t, "TUI-05", "a focused TUI marks the displayed run viewed", func(c *C) {
		dir := h.dir("focus")
		sid, _ := h.createSession("focus", "", dir)
		pane, err := h.startTUI("focus", dir, "-s "+sid)
		if err != nil {
			c.Harnessf("%v", err)
		}
		defer h.kill(pane)
		unread := func() bool {
			s, err := h.session(sid)
			return err == nil && s.Time.Idle > 0 && s.Time.Viewed < s.Time.Idle
		}
		run := func() {
			if err := h.prompt(sid, "PAUSE focus"); err != nil {
				c.Harnessf("%v", err)
			}
			if !h.waitOutcome(sid, "succeeded", 20*time.Second) {
				c.Harnessf("the run did not finish")
			}
			time.Sleep(1500 * time.Millisecond)
		}
		run()
		if !unread() {
			c.Errorf("an unfocused TUI marked the run viewed; the sidebar would never show it unread")
		}
		h.hexKeys(pane, "1b", "5b", "49") // ESC [ I: terminal focus-in
		if !waitFor(3*time.Second, func() bool { return !unread() }) {
			c.Errorf("focus-in (ESC [ I) did not mark the displayed run viewed")
		}
		h.hexKeys(pane, "1b", "5b", "4f") // ESC [ O: focus-out
		time.Sleep(500 * time.Millisecond)
		run()
		if !unread() {
			c.Errorf("after focus-out the TUI still marked the run viewed")
		}
		h.literal(pane, "x")
		if !waitFor(3*time.Second, func() bool { return !unread() }) {
			c.Errorf("a key that reached the TUI did not mark the displayed run viewed")
		}
		h.keys(pane, "BSpace")
	})

	h.check(t, "TUI-06", "the terminal title changes after the TUI enters the alternate screen", func(c *C) {
		dir := h.dir("title")
		log := filepath.Join(h.root, "title-hook.log")
		pane, err := h.window("title", dir)
		if err != nil {
			c.Harnessf("%v", err)
		}
		defer h.kill(pane)
		if out, err := h.ti("set-hook", "-g", "pane-title-changed[99]", fmt.Sprintf("run-shell 'echo #{pane_id} #{alternate_on} >> %s'", log)); err != nil {
			c.Harnessf("set-hook: %v %s", err, out)
		}
		defer h.ti("set-hook", "-gu", "pane-title-changed[99]")
		n := 10
		if h.cfg.Short {
			n = 3
		}
		for i := range n {
			_ = os.WriteFile(log, nil, 0o644)
			h.typeLine(pane, "opencode")
			if !waitFor(15*time.Second, func() bool { return h.altOn(pane) && h.paneCmd(pane) == "opencode" }) {
				c.Harnessf("launch %d: the TUI did not start", i+1)
			}
			time.Sleep(2 * time.Second)
			b, _ := os.ReadFile(log)
			lines := strings.Fields(strings.ReplaceAll(string(b), pane+" ", ""))
			if len(lines) == 0 {
				c.Errorf("launch %d: no title change (the plugin falls back to its 5 s backstop)", i+1)
			} else if lines[0] != "1" {
				c.Errorf("launch %d: the first title change came before the alternate screen (alternate_on values %v)", i+1, lines)
			}
			h.keys(pane, "C-d")
			if !waitFor(10*time.Second, func() bool { return h.paneCmd(pane) == "zsh" && !h.altOn(pane) }) {
				c.Harnessf("launch %d: ctrl+d did not exit the TUI", i+1)
			}
			time.Sleep(500 * time.Millisecond)
		}
	})
}

func firstLines(s string, n int) string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if strings.TrimSpace(l) != "" {
			out = append(out, strings.TrimRight(l, " "))
		}
		if len(out) == n {
			break
		}
	}
	return strings.Join(out, "\n")
}

// writePanes saves the matrix as the de-identified panes.json fixture.
func (h *H) writePanes(facts []PaneFact) error {
	rel := func(p string) (string, error) {
		if p == h.work {
			return "/work", nil
		}
		if strings.HasPrefix(p, h.work+"/") {
			return "/work" + strings.TrimPrefix(p, h.work), nil
		}
		return "", fmt.Errorf("path outside the sandbox work directory: %s", p)
	}
	out := make([]PaneFact, len(facts))
	for i, f := range facts {
		var err error
		out[i] = f
		if out[i].PaneCurrentPath, err = rel(f.PaneCurrentPath); err != nil {
			return err
		}
		if out[i].ForegroundCwd, err = rel(f.ForegroundCwd); err != nil {
			return err
		}
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", " ")
	if err := enc.Encode(out); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(h.cfg.RepoRoot, "testdata", "opencode", "panes.json"), bytes.TrimRight(b.Bytes(), "\n"), 0o644)
}
