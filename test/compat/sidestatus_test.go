//go:build compat

package compat

import (
	"os"
	"strings"
	"testing"
	"time"
)

const sidebarWidth = 36

// clients are the real tmux clients attached in the side-status layer and reused by L5.
var clients []Client

func (h *H) rootBinding() string {
	return h.tiq("list-keys", "-T", "root", "MouseDown1SideStatus")
}

func isPluginBinding(b string) bool {
	return strings.Contains(b, "mouse_status_range") && strings.Contains(b, "switch-client")
}

// clientRow is the 1-based row of a client's sidebar that contains text, or 0.
func (h *H) clientRow(c Client, text string) int {
	for i, l := range strings.Split(sidebarOf(h.screen(c), sidebarWidth), "\n") {
		if strings.Contains(l, text) {
			return i + 1
		}
	}
	return 0
}

// layerSideStatus (SS): the tmux side-status features the plugin depends on, which exist only in tmux master.
func (h *H) layerSideStatus(t *testing.T) {
	h.check(t, "SS-01", "side-status options are set and shown", func(c *C) {
		if v := h.tiq("show-options", "-gv", "side-status"); v == "off" || v == "" {
			c.Errorf("side-status = %q after start -show", v)
		}
		if v := h.tiq("show-options", "-gv", "side-status-width"); v != "36" {
			c.Errorf("side-status-width = %q, want 36", v)
		}
		if v := h.tiq("show-options", "-gv", "side-status-format"); !strings.Contains(v, "@tos_layout_main") {
			c.Errorf("side-status-format does not draw the published layout: %.120q", v)
		}
	})

	h.check(t, "SS-02", "the sidebar click binding is installed", func(c *C) {
		if b := h.rootBinding(); !isPluginBinding(b) {
			c.Errorf("MouseDown1SideStatus binding: %q", b)
		}
	})

	h.check(t, "SS-03", "real clients of different sizes draw the sidebar", func(c *C) {
		var err error
		clients, err = h.attachClients([][2]int{{150, 50}, {80, 40}, {80, 6}})
		if err != nil {
			c.Harnessf("%v", err)
		}
		want := h.summary()
		for _, cl := range clients {
			var first string
			if !waitFor(5*time.Second, func() bool {
				first = strings.TrimSpace(strings.TrimSuffix(strings.SplitN(sidebarOf(h.screen(cl), sidebarWidth), "\n", 2)[0], "│"))
				return first == want
			}) {
				c.Errorf("client %s: first sidebar row %q, published summary %q; screen:\n%s", cl.Session, first, want, firstLines(h.screen(cl), 8))
			}
		}
	})
	if len(clients) == 0 {
		return
	}

	h.check(t, "SS-04", "clicking a group jumps to its TUI across sessions", func(c *C) {
		dir := h.dir("jump")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			c.Harnessf("%v", err)
		}
		_, _ = h.ti("set", "-g", "mouse", "on")
		if out, err := h.ti("new-session", "-d", "-s", "work", "-x", "150", "-y", "40", "-c", h.work); err != nil {
			c.Harnessf("%v %s", err, out)
		}
		out, err := h.ti("split-window", "-d", "-P", "-F", "#{pane_id}", "-t", "work:", "-c", dir)
		if err != nil {
			c.Harnessf("%v %s", err, out)
		}
		tuiPane := strings.TrimSpace(out)
		waitFor(5*time.Second, func() bool { return h.paneCmd(tuiPane) == "zsh" })
		time.Sleep(300 * time.Millisecond)
		h.typeLine(tuiPane, "opencode")
		if !waitFor(15*time.Second, func() bool { return h.altOn(tuiPane) && h.paneCmd(tuiPane) == "opencode" }) {
			c.Harnessf("the TUI did not start")
		}
		window := h.tiq("display", "-p", "-t", tuiPane, "#{window_id}")
		cl := clients[0]
		var row int
		if !waitFor(5*time.Second, func() bool { row = h.clientRow(cl, "▎jump"); return row > 0 }) {
			c.Fatalf("the group does not appear on the client:\n%s", firstLines(h.screen(cl), 20))
		}
		before := h.where(cl)
		h.click(cl, 5, row)
		want := "work " + window + " " + tuiPane
		if !waitFor(3*time.Second, func() bool { return h.where(cl) == want }) {
			c.Errorf("after clicking the group the client is at %q (was %q), want %q", h.where(cl), before, want)
		}
		_, _ = h.ti("switch-client", "-c", cl.TTY, "-t", cl.Session)
		waitFor(3*time.Second, func() bool { return strings.HasPrefix(h.where(cl), cl.Session+" ") })
		time.Sleep(1500 * time.Millisecond) // a quick second click would be a double click
		at := h.where(cl)
		h.click(cl, 5, 1)
		time.Sleep(time.Second)
		if got := h.where(cl); got != at {
			c.Errorf("clicking the summary row moved the client from %q to %q", at, got)
		}
		h.keys(tuiPane, "C-d")
	})

	h.check(t, "SS-05", "stopping the plugin restores the tmux defaults", func(c *C) {
		if err := h.stopDaemon(); err != nil {
			c.Harnessf("%v", err)
		}
		if b := h.rootBinding(); isPluginBinding(b) || !strings.Contains(b, "switch-client -t =") {
			c.Errorf("binding after stop: %q, want tmux's default switch-client -t =", b)
		}
		if v := h.tiq("show-options", "-gv", "side-status-format"); strings.Contains(v, "OPENCODE") {
			c.Errorf("side-status-format still holds the plugin layout after stop")
		}
		if err := h.startDaemon(); err != nil {
			c.Harnessf("restart: %v", err)
		}
	})
}
