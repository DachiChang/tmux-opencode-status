//go:build compat

package compat

import (
	"syscall"
	"testing"
	"time"
)

// layerSlow (L6): situations only timeouts and the low-frequency catch-up can detect.
func (h *H) layerSlow(t *testing.T) {
	h.check(t, "SL-01", "a silent event stream turns into unknown, then recovers", func(c *C) {
		d, err := h.disc()
		if err != nil {
			c.Harnessf("%v", err)
		}
		if _, ok := until(10*time.Second, func() bool { return !h.unknown() }); !ok {
			c.Harnessf("the sidebar is not connected before the test: %q", h.summary())
		}
		start := time.Now()
		if err := syscall.Kill(d.PID, syscall.SIGSTOP); err != nil {
			c.Harnessf("%v", err)
		}
		resumed := false
		defer func() {
			if !resumed {
				_ = syscall.Kill(d.PID, syscall.SIGCONT)
			}
		}()
		// The plugin times out 45 s after the last data (heartbeats come every 15 s); the target adds 5 s to react.
		if _, ok := until(60*time.Second, h.unknown); !ok {
			c.Errorf("a silent stream never turned into the unknown state")
		} else {
			c.Timed("silent stream (SIGSTOP of the service)", time.Since(start), 50*time.Second)
		}
		_ = syscall.Kill(d.PID, syscall.SIGCONT)
		resumed = true
		start = time.Now()
		if _, ok := until(30*time.Second, func() bool { return !h.unknown() }); !ok {
			c.Errorf("the sidebar did not recover after SIGCONT: %q", h.summary())
		} else {
			c.Timed("recovery after SIGCONT", time.Since(start), backstop)
		}
	})

	h.check(t, "SL-02", "TUI start and exit with terminal titles off", func(c *C) {
		pane, err := h.window("notitle", h.dir("notitle"))
		if err != nil {
			c.Harnessf("%v", err)
		}
		defer h.kill(pane)
		if out, err := h.ti("set", "-w", "-t", pane, "allow-set-title", "off"); err != nil {
			c.Harnessf("allow-set-title: %v %s", err, out)
		}
		shown := func() bool { _, ok := h.group("notitle"); return ok }
		for i := range 3 {
			h.typeLine(pane, "opencode")
			if _, ok := until(15*time.Second, func() bool { return h.altOn(pane) && h.paneCmd(pane) == "opencode" }); !ok {
				c.Harnessf("launch %d: the TUI did not start", i+1)
			}
			start := time.Now()
			if _, ok := until(20*time.Second, shown); !ok {
				c.Errorf("launch %d: the TUI did not appear", i+1)
				continue
			}
			c.Timed("TUI start with titles off", time.Since(start), backstop)
			time.Sleep(2 * time.Second)
			h.keys(pane, "C-d")
			if _, ok := until(10*time.Second, func() bool { return !h.altOn(pane) }); !ok {
				c.Harnessf("launch %d: ctrl+d did not exit the TUI", i+1)
			}
			start = time.Now()
			if _, ok := until(20*time.Second, func() bool { return !shown() }); !ok {
				c.Errorf("exit %d: the TUI did not leave the sidebar", i+1)
				continue
			}
			c.Timed("TUI exit with titles off", time.Since(start), backstop)
			time.Sleep(time.Second)
		}
	})
}
