//go:build compat

package compat

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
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
		fmt.Fprintf(os.Stderr, "compat: OpenCode %s with %s\n", cfg.OpencodeVersion, cfg.TmuxBin)
		h, err = setup(cfg, report)
	}
	setupErr = err
	if h != nil {
		report.Header = []string{
			"OpenCode " + or(h.ocVersion, cfg.OpencodeVersion) + ", " + h.tmuxVersion + ", plugin " + h.pluginV + " (" + h.pluginCommit + ")",
		}
	}
	code := m.Run()
	if h != nil {
		h.cleanup()
	}
	fmt.Fprint(os.Stderr, report.Summary())
	if report.Passed() {
		fmt.Fprintf(os.Stderr, "Every check passed: testdata/opencode/ now holds the %s fixtures and BASELINE. Review `git diff` and commit.\n", cfg.OpencodeVersion)
	} else {
		fmt.Fprintln(os.Stderr, "Fixtures and BASELINE were left unchanged.")
	}
	os.Exit(code)
}

func or(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// TestCompat runs every layer in order against one sandbox. When every check passes, it rewrites the fixtures and
// BASELINE from this run.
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
	if report.Results[len(report.Results)-1].Status != Pass {
		return
	}
	t.Run("L4", func(t *testing.T) { h.layerTUI(t) })
	t.Run("SS", func(t *testing.T) { h.layerSideStatus(t) })
	t.Run("L5", func(t *testing.T) { h.layerPlugin(t) })
	t.Run("L6", func(t *testing.T) { h.layerSlow(t) })
	if report.Passed() {
		h.check(t, "BASE-01", "update the fixtures and BASELINE", h.updateBaseline)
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

// fixtureFiles are the files of testdata/opencode/ a passing run rewrites.
var fixtureFiles = []string{"snapshots.json", "events.sse", "bootstrap.json", "panes.json", "BASELINE"}

// updateBaseline writes the de-identified recordings of this run and BASELINE, then runs the contract tests on
// them. If those fail, the previous files are restored.
func (h *H) updateBaseline(c *C) {
	dir := filepath.Join(h.cfg.RepoRoot, "testdata", "opencode")
	saved := map[string][]byte{}
	for _, f := range fixtureFiles {
		b, err := os.ReadFile(filepath.Join(dir, f))
		if err != nil {
			c.Harnessf("back up %s: %v", f, err)
		}
		saved[f] = b
	}
	restore := func() {
		for f, b := range saved {
			_ = os.WriteFile(filepath.Join(dir, f), b, 0o644)
		}
	}
	raw := filepath.Join(h.root, "raw")
	cmd := exec.Command("python3", filepath.Join(h.cfg.RepoRoot, "scripts", "contract", "deidentify.py"),
		filepath.Join(raw, "scenario.json"), filepath.Join(raw, "scenario.sse"), filepath.Join(raw, "bootstrap.json"), dir)
	if out, err := cmd.CombinedOutput(); err != nil {
		restore()
		c.Harnessf("deidentify.py: %v\n%s", err, out)
	}
	if err := h.writePanes(h.paneFacts, dir); err != nil {
		restore()
		c.Harnessf("panes.json: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "BASELINE"), []byte(h.ocVersion+"\n"), 0o644); err != nil {
		restore()
		c.Harnessf("BASELINE: %v", err)
	}
	test := exec.Command("go", "test", "-count=1", "./internal/contract/")
	test.Dir = h.cfg.RepoRoot
	if out, err := test.CombinedOutput(); err != nil {
		restore()
		c.Fatalf("the contract tests fail with this run's fixtures, so the previous ones were restored: %v\n%s", err, out)
	}
}
