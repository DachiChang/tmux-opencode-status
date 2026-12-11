//go:build compat

package compat

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/DachiChang/tmux-opencode-status/internal/ocsrc"
)

var (
	h        *H
	setupErr error
	report   = &Report{Started: time.Now()}
)

func TestMain(m *testing.M) {
	cfg, err := loadConfig()
	if err == nil {
		fmt.Fprintf(os.Stderr, "compat: preparing the sandbox (OpenCode %s, %s)\n", or(cfg.OpencodeBin, cfg.OpencodeVersion), cfg.TmuxBin)
		h, err = setup(cfg, report)
	}
	setupErr = err
	if h != nil {
		report.Header = []string{
			"OpenCode: " + h.ocVersion + " (" + or(cfg.OpencodeBin, "release download") + ")",
			"tmux: " + h.tmuxVersion + " (" + cfg.TmuxBin + ")",
			"Plugin: " + h.pluginV + ", commit " + h.pluginCommit,
			fmt.Sprintf("Mode: %s%s", map[bool]string{true: "short", false: "full"}[cfg.Short], map[bool]string{true: ", recording fixtures", false: ""}[cfg.Record]),
			"Sandbox: " + h.root + map[bool]string{true: " (kept)", false: " (removed)"}[cfg.Keep],
		}
	}
	code := m.Run()
	if h != nil {
		h.cleanup()
	}
	name := "setup-error"
	if h != nil {
		name = "opencode-" + h.ocVersion + "_" + regexp.MustCompile(`[^A-Za-z0-9.-]+`).ReplaceAllString(h.tmuxVersion, "-")
	}
	p, err := report.write(filepath.Join(cfg.RepoRoot, "test", "compat", "out"), name)
	fmt.Fprintf(os.Stderr, "\n%s\n", report.Summary())
	if err == nil {
		fmt.Fprintf(os.Stderr, "Report: %s\n", p)
	}
	os.Exit(code)
}

func or(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// TestCompat runs every layer in order against one sandbox. Later layers rely on state from earlier ones only
// through the sandbox (service, tmux server, daemon), never through shared variables, except the fixtures recorded in L3.
func TestCompat(t *testing.T) {
	if setupErr != nil {
		report.add(&Result{ID: "H-00", Title: "sandbox setup", Status: Harness, Details: []string{setupErr.Error()}})
		t.Fatalf("HARNESS ERROR: sandbox setup: %v", setupErr)
	}
	h.check(t, "H-01", "sandbox preflight", h.preflight)
	if t.Failed() {
		return
	}
	t.Run("L2", func(t *testing.T) { h.layerAPI(t) })
	t.Run("L3", func(t *testing.T) { h.layerScenario(t) })
	ok := true
	h.check(t, "H-02", "tmux server and plugin daemon start", func(c *C) {
		if err := h.startTmux(); err != nil {
			c.Harnessf("%v", err)
		}
		if err := h.paneSanity(); err != nil {
			c.Harnessf("%v", err)
		}
		if err := h.startDaemon(); err != nil {
			c.Fatalf("%v", err)
		}
	})
	for _, r := range report.Results {
		if r.ID == "H-02" && r.Status != Pass {
			ok = false
		}
	}
	if !ok {
		return
	}
	t.Run("L4", func(t *testing.T) { h.layerTUI(t) })
	t.Run("SS", func(t *testing.T) { h.layerSideStatus(t) })
	t.Run("L5", func(t *testing.T) { h.layerPlugin(t) })
	t.Run("L6", func(t *testing.T) { h.layerSlow(t) })
	if h.cfg.Record {
		h.check(t, "R-01", "recorded fixtures pass the contract tests", h.verifyRecorded)
	}
}

// preflight refuses to run against anything but the sandbox.
func (h *H) preflight(c *C) {
	d, err := h.disc()
	if err != nil {
		c.Harnessf("discovery: %v", err)
	}
	if !strings.HasPrefix(h.discoveryPath(), h.root+"/") {
		c.Harnessf("discovery file %s is outside the sandbox", h.discoveryPath())
	}
	if h.svcPort == UserServicePort {
		c.Harnessf("sandbox service uses the user's default port %d", UserServicePort)
	}
	if d.Version != h.ocVersion {
		c.Harnessf("service reports version %q, binary %q", d.Version, h.ocVersion)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := (ocsrc.Source{Path: h.discoveryPath()}).Dial(ctx); err != nil {
		c.Fatalf("the plugin's client cannot connect to the sandbox service: %v", err)
	}
	c.Logf("service %s, pid %d, mock provider on port %d", d.URL, d.PID, h.mockPort)
}

// paneSanity checks that a shell in the observed server runs the sandbox opencode.
func (h *H) paneSanity() error {
	pane, err := h.window("sanity", h.work)
	if err != nil {
		return err
	}
	defer h.kill(pane)
	out := filepath.Join(h.root, "sanity.txt")
	h.typeLine(pane, "{ command -v opencode; opencode --version; } > "+out+" 2>&1")
	if !waitFor(10*time.Second, func() bool { b, _ := os.ReadFile(out); return strings.Count(string(b), "\n") >= 2 }) {
		b, _ := os.ReadFile(out)
		return fmt.Errorf("shell sanity check produced %q; screen:\n%s", b, h.capture(pane))
	}
	b, _ := os.ReadFile(out)
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if lines[0] != h.opencode || !strings.Contains(lines[1], h.ocVersion) {
		return fmt.Errorf("shells in the sandbox run %q (%s), want %s %s", lines[0], lines[1], h.opencode, h.ocVersion)
	}
	return nil
}

// verifyRecorded runs the contract tests against the fixtures this run wrote.
func (h *H) verifyRecorded(c *C) {
	cmd := exec.Command("go", "test", "-count=1", "./internal/contract/")
	cmd.Dir = h.cfg.RepoRoot
	out, err := cmd.CombinedOutput()
	if err != nil {
		c.Fatalf("go test ./internal/contract with the recorded fixtures: %v\n%s", err, out)
	}
	c.Logf("%s", strings.TrimSpace(string(out)))
}
