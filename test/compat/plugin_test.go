//go:build compat

package compat

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/DachiChang/tmux-opencode-status/internal/ocsrc"
)

const (
	statusTarget = time.Second      // status changes, tabs, mode, TUI start and exit with titles on
	backstop     = 10 * time.Second // changes only the low-frequency catch-up can see
)

// unknown reports whether the sidebar shows the service as unavailable (every tab is a data problem).
func (h *H) unknown() bool { return strings.Contains(h.summary(), "!") }

// layerPlugin (L5): the real daemon with real TUIs shows the right status in time and recovers from service trouble.
func (h *H) layerPlugin(t *testing.T) {
	statusDir := h.dir("status")
	var S, child, grand string
	var statusPane string

	h.check(t, "E2E-01", "status changes reach the sidebar", func(c *C) {
		var err error
		if S, err = h.createSession("e2e", "", statusDir); err != nil {
			c.Harnessf("%v", err)
		}
		child, _ = h.createSession("child", S, statusDir)
		grand, _ = h.createSession("grandchild", child, statusDir)
		if statusPane, err = h.startTUI("status", statusDir, "-s "+S); err != nil {
			c.Harnessf("%v", err)
		}
		if _, ok := until(5*time.Second, func() bool { return h.sym("status", "e2e") == "·" }); !ok {
			c.Fatalf("the tab did not appear idle:\n%s", h.layout())
		}
		step := func(name string, act func() error, sym string) {
			c.Helper()
			start := time.Now()
			if err := act(); err != nil {
				c.Harnessf("%s: %v", name, err)
			}
			if _, ok := until(5*time.Second, func() bool { return h.sym("status", "e2e") == sym }); !ok {
				c.Errorf("%s: the tab shows %q, want %q", name, h.sym("status", "e2e"), sym)
				return
			}
			c.Timed("status change", time.Since(start), statusTarget)
		}
		var per, frm string
		step("permission in a grandchild", func() (err error) { per, err = h.ask(grand); return }, "?")
		step("permission replied", func() error { return h.reply(grand, per) }, "·")
		step("form in a child", func() (err error) { frm, err = h.form(child); return }, "?")
		step("form cancelled", func() error { return h.cancelForm(child, frm) }, "·")
		step("run started", func() error { return h.prompt(S, "PAUSE e2e") }, "●")
		if _, ok := until(15*time.Second, func() bool { return h.sym("status", "e2e") == "◆" }); !ok {
			c.Errorf("a successful run did not end finished unread: %q", h.sym("status", "e2e"))
		}
		step("marked viewed", func() error { return h.view(S) }, "·")
		step("provider failure", func() error { return h.prompt(S, "FAIL e2e") }, "✗")
		step("failure viewed", func() error { return h.view(S) }, "·")
		step("long run started", func() error { return h.prompt(S, "SLOW e2e") }, "●")
		time.Sleep(time.Second)
		step("user interruption", func() error { return h.interrupt(S) }, "◆")
		step("interruption viewed", func() error { return h.view(S) }, "·")
		step("a grandchild runs", func() error { return h.prompt(grand, "PAUSE grandchild") }, "●")
		// When the grandchild finishes, OpenCode wakes its ancestors; wait for the family to settle.
		until(30*time.Second, func() bool { a, _ := h.active(); return len(a) == 0 })
		time.Sleep(500 * time.Millisecond)
		_ = h.view(S)
		until(3*time.Second, func() bool { return h.sym("status", "e2e") == "·" })
		start := time.Now()
		if err := h.rename(S, "e2e renamed"); err != nil {
			c.Harnessf("%v", err)
		}
		if _, ok := until(5*time.Second, func() bool { return h.sym("status", "e2e renamed") != "" }); !ok {
			c.Errorf("the renamed title did not reach the sidebar")
		} else {
			c.Timed("status change", time.Since(start), statusTarget)
		}
		_ = h.rename(S, "e2e")
		until(5*time.Second, func() bool { return h.sym("status", "e2e") != "" })
	})

	h.check(t, "E2E-02", "a deleted session shows missing, then its row leaves", func(c *C) {
		dir := h.dir("deleted")
		D, _ := h.createSession("doomed", "", dir)
		pane, err := h.startTUI("deleted", dir, "-s "+D)
		if err != nil {
			c.Harnessf("%v", err)
		}
		defer h.kill(pane)
		if _, ok := until(5*time.Second, func() bool { return h.sym("deleted", "doomed") == "·" }); !ok {
			c.Harnessf("the tab did not appear")
		}
		start := time.Now()
		sawMissing := false
		if err := h.deleteSession(D); err != nil {
			c.Harnessf("%v", err)
		}
		_, ok := until(10*time.Second, func() bool {
			s := h.sym("deleted", "doomed")
			sawMissing = sawMissing || s == "!"
			return s == ""
		})
		if !ok {
			c.Errorf("the deleted tab stays as %q", h.sym("deleted", "doomed"))
			return
		}
		c.Timed("deleted session row removed", time.Since(start), statusTarget)
		if !sawMissing {
			c.Logf("the row left before the missing state was visible")
		}
	})

	h.check(t, "E2E-03", "tabs added and closed in the TUI, and mode switches", func(c *C) {
		dir := h.dir("tabsui")
		pane, err := h.startTUI("tabsui", dir, "")
		if err != nil {
			c.Harnessf("%v", err)
		}
		defer h.kill(pane)
		rows := func() int {
			r, _ := h.group("tabsui")
			if len(r) == 1 && r[0].Title == "No tabs" {
				return 0
			}
			return len(r)
		}
		if _, ok := until(5*time.Second, func() bool { _, shown := h.group("tabsui"); return shown && rows() == 0 }); !ok {
			c.Fatalf("a TUI on its home screen is not shown as a group without tabs:\n%s", h.layout())
		}
		h.literal(pane, "hello sidebar")
		time.Sleep(300 * time.Millisecond)
		start := time.Now()
		h.keys(pane, "Enter")
		if _, ok := until(5*time.Second, func() bool { return rows() == 1 }); !ok {
			if ids, _ := h.tabsIn(dir); len(ids) == 0 {
				c.Harnessf("the prompt did not open a tab in the TUI")
			}
			c.Fatalf("a new tab did not reach the sidebar")
		}
		c.Timed("tab added", time.Since(start), statusTarget)
		time.Sleep(time.Second)
		h.keys(pane, "C-x")
		time.Sleep(100 * time.Millisecond)
		start = time.Now()
		h.keys(pane, "w")
		if _, ok := until(5*time.Second, func() bool { return rows() == 0 }); !ok {
			if ids, _ := h.tabsIn(dir); len(ids) != 0 {
				c.Harnessf("<leader>w did not close the tab")
			}
			c.Fatalf("a closed tab stays in the sidebar")
		}
		c.Timed("tab closed", time.Since(start), statusTarget)
		for _, mode := range []string{"global", "cwd"} {
			start := time.Now()
			_, _ = h.ti("set", "-g", "@opencode-status-mode", mode)
			want := map[string]string{"global": "GLOBAL", "cwd": "tabsui"}[mode]
			if _, ok := until(5*time.Second, func() bool { _, shown := h.group(want); return shown }); !ok {
				c.Errorf("mode %s did not reach the sidebar:\n%s", mode, h.layout())
				continue
			}
			c.Timed("mode switch", time.Since(start), statusTarget)
		}
	})

	h.check(t, "E2E-04", "one change reaches every attached client", func(c *C) {
		if len(clients) < 3 {
			c.Harnessf("no attached clients")
		}
		per, err := h.ask(S)
		if err != nil {
			c.Harnessf("%v", err)
		}
		start := time.Now()
		for _, cl := range clients {
			if _, ok := until(5*time.Second, func() bool {
				return strings.Contains(strings.SplitN(sidebarOf(h.screen(cl), sidebarWidth), "\n", 2)[0], "?")
			}); !ok {
				c.Errorf("client %s did not show the approval in its summary", cl.Session)
				continue
			}
			c.Timed("change on every client", time.Since(start), statusTarget)
		}
		small := clients[len(clients)-1]
		if h.clientRow(small, "e2e") != 0 && strings.Count(h.layout(), "\n") > 6 {
			c.Errorf("the 6-row client shows rows beyond its height")
		}
		if err := h.reply(S, per); err != nil {
			c.Harnessf("%v", err)
		}
		until(5*time.Second, func() bool { return h.sym("status", "e2e") == "·" })
	})

	h.check(t, "E2E-05", "TUI start and exit in an existing shell", func(c *C) {
		dir := h.dir("launch")
		pane, err := h.window("launch", dir)
		if err != nil {
			c.Harnessf("%v", err)
		}
		defer h.kill(pane)
		n := 11
		if h.cfg.Short {
			n = 3
		}
		shown := func() bool { _, ok := h.group("launch"); return ok }
		for i := range n {
			h.typeLine(pane, "opencode")
			if _, ok := until(15*time.Second, func() bool { return h.altOn(pane) && h.paneCmd(pane) == "opencode" }); !ok {
				c.Harnessf("launch %d: the TUI did not start", i+1)
			}
			start := time.Now()
			if _, ok := until(15*time.Second, shown); !ok {
				c.Errorf("launch %d: the TUI did not appear", i+1)
				continue
			}
			c.Timed("TUI start (from the alternate screen)", time.Since(start), statusTarget)
			time.Sleep(2 * time.Second)
			h.keys(pane, "C-d")
			if _, ok := until(10*time.Second, func() bool { return !h.altOn(pane) }); !ok {
				c.Harnessf("launch %d: ctrl+d did not exit the TUI", i+1)
			}
			start = time.Now()
			if _, ok := until(15*time.Second, func() bool { return !shown() }); !ok {
				c.Errorf("exit %d: the TUI did not leave the sidebar", i+1)
				continue
			}
			c.Timed("TUI exit (from leaving the alternate screen)", time.Since(start), statusTarget)
			time.Sleep(time.Second)
		}
	})

	h.check(t, "E2E-06", "a killed pane and a killed TUI leave the sidebar", func(c *C) {
		dir := h.dir("killed")
		shown := func() bool { _, ok := h.group("killed"); return ok }
		pane, err := h.startTUI("killed", dir, "")
		if err != nil {
			c.Harnessf("%v", err)
		}
		until(5*time.Second, shown)
		start := time.Now()
		h.kill(pane)
		if _, ok := until(15*time.Second, func() bool { return !shown() }); !ok {
			c.Errorf("a killed pane stays in the sidebar")
		} else {
			c.Timed("pane killed", time.Since(start), backstop)
		}
		if pane, err = h.startTUI("killed", dir, ""); err != nil {
			c.Harnessf("%v", err)
		}
		defer h.kill(pane)
		until(5*time.Second, shown)
		leader := h.fgLeader(pane)
		start = time.Now()
		if err := syscall.Kill(leader, syscall.SIGKILL); err != nil {
			c.Harnessf("kill %d: %v", leader, err)
		}
		if _, ok := until(15*time.Second, func() bool { return !shown() }); !ok {
			c.Errorf("a TUI killed with SIGKILL stays in the sidebar (pane reports %q, alternate_on %v)", h.paneCmd(pane), h.altOn(pane))
		} else {
			c.Timed("TUI killed with SIGKILL", time.Since(start), backstop)
		}
	})

	h.check(t, "E2E-07", "a plugin started mid-flight shows pending approvals already deep in a family", func(c *C) {
		famDir, deepDir := h.dir("fam52"), h.dir("deep")
		F, _ := h.createSession("wide", "", famDir)
		var kids []string
		for i := range 52 {
			k, _ := h.createSession(fmt.Sprintf("k%d", i), F, famDir)
			kids = append(kids, k)
		}
		Q, _ := h.createSession("deep", "", deepDir)
		q1, _ := h.createSession("c", Q, deepDir)
		q2, _ := h.createSession("g", q1, deepDir)
		q3, _ := h.createSession("gg", q2, deepDir)
		p1, err := h.startTUI("fam52", famDir, "-s "+F)
		if err != nil {
			c.Harnessf("%v", err)
		}
		defer h.kill(p1)
		p2, err := h.startTUI("deep", deepDir, "-s "+Q)
		if err != nil {
			c.Harnessf("%v", err)
		}
		defer h.kill(p2)
		if _, ok := until(5*time.Second, func() bool { return h.sym("fam52", "wide") == "·" && h.sym("deep", "deep") == "·" }); !ok {
			c.Harnessf("the tabs did not appear:\n%s", h.layout())
		}
		if err := h.stopDaemon(); err != nil {
			c.Harnessf("%v", err)
		}
		// The page order is newest first, so the oldest child is on the second page of 50.
		if _, err := h.ask(kids[0]); err != nil {
			c.Harnessf("%v", err)
		}
		if _, err := h.ask(q3); err != nil {
			c.Harnessf("%v", err)
		}
		start := time.Now()
		if err := h.startDaemon(); err != nil {
			c.Harnessf("%v", err)
		}
		if _, ok := until(10*time.Second, func() bool { return h.sym("fam52", "wide") == "?" && h.sym("deep", "deep") == "?" }); !ok {
			c.Errorf("after start: wide=%q (approval on a second-page child), deep=%q (approval on a great-grandchild)", h.sym("fam52", "wide"), h.sym("deep", "deep"))
		} else {
			c.Timed("start with existing approvals", time.Since(start), 5*time.Second)
		}
		h.clearPending(famDir)
		h.clearPending(deepDir)
	})

	h.check(t, "E2E-08", "service restart: reconnect with fresh state", func(c *C) {
		if _, err := h.ask(S); err != nil {
			c.Harnessf("%v", err)
		}
		if _, ok := until(5*time.Second, func() bool { return h.sym("status", "e2e") == "?" }); !ok {
			c.Harnessf("the approval did not show")
		}
		before, _ := h.disc()
		start := time.Now()
		if out, err := h.sh(h.opencode, "service", "restart"); err != nil {
			c.Harnessf("service restart: %v %s", err, out)
		}
		after, err := h.disc()
		if err != nil {
			c.Fatalf("%v", err)
		}
		if after.PID == before.PID {
			c.Errorf("the restarted service kept pid %d", after.PID)
		}
		// Pending approvals do not survive a restart; the plugin must reconcile from fresh reads.
		if _, ok := until(backstop, func() bool { return !h.unknown() && h.sym("status", "e2e") == "·" }); !ok {
			c.Errorf("after restart: summary %q, tab %q", h.summary(), h.sym("status", "e2e"))
		} else {
			c.Timed("reconnect after service restart", time.Since(start), backstop)
		}
	})

	h.check(t, "E2E-09", "service SIGTERM during a run: unknown, then a TUI's new service is followed", func(c *C) {
		if statusPane == "" || !h.altOn(statusPane) {
			c.Harnessf("no TUI is running to replace the service")
		}
		stream, err := h.openStream(ocsrc.SSETypes, nil)
		if err != nil || stream.Status != 200 {
			c.Harnessf("stream: %v", err)
		}
		if err := h.prompt(S, "PAUSE before sigterm"); err != nil {
			c.Harnessf("%v", err)
		}
		if _, ok := until(5*time.Second, func() bool { return h.sym("status", "e2e") == "●" }); !ok {
			c.Harnessf("the run did not start")
		}
		before, _ := h.disc()
		start := time.Now()
		if err := syscall.Kill(before.PID, syscall.SIGTERM); err != nil {
			c.Harnessf("%v", err)
		}
		if _, ok := until(5*time.Second, h.unknown); !ok {
			c.Errorf("the sidebar did not show the service as unavailable")
		} else {
			c.Timed("unknown after service SIGTERM", time.Since(start), 5*time.Second)
		}
		waitFor(5*time.Second, stream.Ended)
		stream.Close()
		replaced := waitFor(30*time.Second, func() bool { d, err := h.disc(); return err == nil && d.PID != before.PID })
		if !replaced {
			c.Harnessf("no TUI replaced the stopped service within 30 s")
		}
		if _, ok := until(30*time.Second, func() bool { return !h.unknown() && h.sym("status", "e2e") == "◆" }); !ok {
			s, _ := h.session(S)
			c.Errorf("after the replacement: summary %q, tab %q, outcome %q", h.summary(), h.sym("status", "e2e"), s.Outcome)
		} else {
			c.Timed("resumed run finished after a TUI replaced the service", time.Since(start), 30*time.Second)
		}
		_ = h.view(S)
	})

	h.slow(t, "E2E-10", "an idle daemon only reads", func(c *C) {
		log := filepath.Join(h.root, "tmux-calls.log")
		wrapper := fmt.Sprintf("#!/bin/sh\necho \"$*\" >> %q\nexec %q \"$@\"\n", log, h.cfg.TmuxBin)
		if err := h.stopDaemon(); err != nil {
			c.Harnessf("%v", err)
		}
		_ = os.Remove(h.tmux)
		if err := os.WriteFile(h.tmux, []byte(wrapper), 0o755); err != nil {
			c.Harnessf("%v", err)
		}
		defer func() {
			_ = h.stopDaemon()
			_ = os.Remove(h.tmux)
			_ = os.Symlink(h.cfg.TmuxBin, h.tmux)
			_ = h.startDaemon()
		}()
		if err := h.startDaemon(); err != nil {
			c.Harnessf("%v", err)
		}
		time.Sleep(8 * time.Second)
		_ = os.WriteFile(log, nil, 0o644)
		pid := h.daemonPID()
		cpu0 := cpuTime(pid)
		time.Sleep(60 * time.Second)
		used := cpuTime(pid) - cpu0
		b, _ := os.ReadFile(log)
		var writes []string
		calls := 0
		for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
			if l == "" {
				continue
			}
			calls++
			if strings.Contains(l, "set-option") || strings.Contains(l, " set ") || strings.Contains(l, "source-file") {
				writes = append(writes, l)
			}
		}
		c.Logf("60 s idle: %d tmux calls, %v CPU", calls, used)
		if len(writes) > 0 {
			c.Errorf("an idle daemon wrote tmux state %d times: %.200s", len(writes), strings.Join(writes, " | "))
		}
		if used > time.Second {
			c.Errorf("an idle daemon used %v of CPU in 60 s", used)
		}
	})
}

// cpuTime is the user+system CPU time of pid.
func cpuTime(pid int) time.Duration {
	out, _ := exec.Command("ps", "-o", "cputime=", "-p", strconv.Itoa(pid)).Output()
	s := strings.TrimSpace(string(out)) // [[hh:]mm:]ss.cc
	parts := strings.Split(s, ":")
	var d time.Duration
	for _, p := range parts {
		f, _ := strconv.ParseFloat(p, 64)
		d = d*60 + time.Duration(f*float64(time.Second))
	}
	return d
}
