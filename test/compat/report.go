//go:build compat

package compat

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

// Status is the result of one check.
type Status string

const (
	Pass    Status = "PASS"
	Fail    Status = "FAIL"
	Harness Status = "HARNESS ERROR"
	Skipped Status = "SKIP"
)

// Result records one check for the report.
type Result struct {
	ID, Title string
	Status    Status
	Details   []string
	Took      time.Duration
}

// Timing records measured latencies of one situation against its target.
type Timing struct {
	ID, Situation string
	Target        time.Duration
	Samples       []time.Duration
}

// Report collects results in run order and writes the Markdown report.
type Report struct {
	mu      sync.Mutex
	Header  []string
	Results []*Result
	Timings []*Timing
	Started time.Time
}

func (r *Report) add(res *Result) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.Results = append(r.Results, res)
}

func (r *Report) timing(id, situation string, target, d time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, t := range r.Timings {
		if t.ID == id && t.Situation == situation {
			t.Samples = append(t.Samples, d)
			return
		}
	}
	r.Timings = append(r.Timings, &Timing{ID: id, Situation: situation, Target: target, Samples: []time.Duration{d}})
}

// C is the context of one running check. Errorf and Fatalf report a contract failure; Harnessf reports that
// the test environment could not set up or drive OpenCode or tmux, so the contract was not evaluated.
type C struct {
	*testing.T
	h   *H
	res *Result
}

func (c *C) Errorf(format string, args ...any) {
	c.T.Helper()
	msg := fmt.Sprintf(format, args...)
	c.res.Details = append(c.res.Details, msg)
	if c.res.Status == Pass {
		c.res.Status = Fail
	}
	c.T.Errorf("%s", msg)
}

func (c *C) Fatalf(format string, args ...any) {
	c.T.Helper()
	c.Errorf(format, args...)
	c.T.FailNow()
}

func (c *C) Harnessf(format string, args ...any) {
	c.T.Helper()
	msg := fmt.Sprintf(format, args...)
	c.res.Details = append(c.res.Details, "harness: "+msg)
	c.res.Status = Harness
	c.T.Errorf("HARNESS ERROR: %s", msg)
	c.T.FailNow()
}

// Logf adds a detail line to the report without changing the status.
func (c *C) Logf(format string, args ...any) {
	c.T.Helper()
	msg := fmt.Sprintf(format, args...)
	c.res.Details = append(c.res.Details, msg)
	c.T.Logf("%s", msg)
}

// Timed records a latency sample and fails the check when it exceeds target.
func (c *C) Timed(situation string, d, target time.Duration) {
	c.T.Helper()
	c.h.report.timing(c.res.ID, situation, target, d)
	if d > target {
		c.Errorf("%s took %v, target %v", situation, d.Round(10*time.Millisecond), target)
	}
}

// check runs one check as a subtest and records its result.
func (h *H) check(t *testing.T, id, title string, fn func(c *C)) {
	t.Helper()
	res := &Result{ID: id, Title: title, Status: Pass}
	h.report.add(res)
	start := time.Now()
	t.Run(id+"_"+strings.ReplaceAll(title, " ", "_"), func(t *testing.T) {
		defer func() { res.Took = time.Since(start) }()
		fn(&C{T: t, h: h, res: res})
	})
}

// slow runs a check that short mode skips.
func (h *H) slow(t *testing.T, id, title string, fn func(c *C)) {
	t.Helper()
	if h.cfg.Short {
		h.skip(id, title, "skipped in short mode")
		return
	}
	h.check(t, id, title, fn)
}

// skip records a check that was not run (for example in short mode).
func (h *H) skip(id, title, why string) {
	h.report.add(&Result{ID: id, Title: title, Status: Skipped, Details: []string{why}})
}

func (r *Report) counts() map[Status]int {
	n := map[Status]int{}
	for _, res := range r.Results {
		n[res.Status]++
	}
	return n
}

// Markdown renders the report.
func (r *Report) Markdown() string {
	var b strings.Builder
	n := r.counts()
	verdict := "PASS"
	if n[Fail] > 0 {
		verdict = "FAIL"
	} else if n[Harness] > 0 {
		verdict = "HARNESS ERROR"
	}
	fmt.Fprintf(&b, "# Compatibility report: %s\n\n", verdict)
	for _, l := range r.Header {
		fmt.Fprintf(&b, "- %s\n", l)
	}
	fmt.Fprintf(&b, "- Duration: %v\n", time.Since(r.Started).Round(time.Second))
	fmt.Fprintf(&b, "- Results: %d pass, %d fail, %d harness error, %d skipped\n\n", n[Pass], n[Fail], n[Harness], n[Skipped])

	b.WriteString("## Checks\n\n| ID | Check | Result | Time |\n| --- | --- | --- | --- |\n")
	for _, res := range r.Results {
		fmt.Fprintf(&b, "| %s | %s | %s | %v |\n", res.ID, res.Title, res.Status, res.Took.Round(100*time.Millisecond))
	}
	var bad []*Result
	for _, res := range r.Results {
		if res.Status == Fail || res.Status == Harness {
			bad = append(bad, res)
		}
	}
	if len(bad) > 0 {
		b.WriteString("\n## Failures\n")
		for _, res := range bad {
			fmt.Fprintf(&b, "\n### %s %s (%s)\n\n```\n%s\n```\n", res.ID, res.Title, res.Status, strings.Join(res.Details, "\n"))
		}
	}
	if len(r.Timings) > 0 {
		b.WriteString("\n## Timings\n\n| Check | Situation | Target | Measured |\n| --- | --- | --- | --- |\n")
		for _, t := range r.Timings {
			fmt.Fprintf(&b, "| %s | %s | %s | %s |\n", t.ID, t.Situation, fmtDur(t.Target), span(t.Samples))
		}
	}
	return b.String()
}

func span(ds []time.Duration) string {
	s := append([]time.Duration(nil), ds...)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	lo, hi := fmtDur(s[0]), fmtDur(s[len(s)-1])
	out := lo
	if lo != hi {
		out = lo + "–" + hi
	}
	if len(s) > 1 {
		out += fmt.Sprintf(" over %d", len(s))
	}
	return out
}

func fmtDur(d time.Duration) string {
	if d >= 10*time.Second {
		return fmt.Sprintf("%.1f s", d.Seconds())
	}
	return fmt.Sprintf("%.2f s", d.Seconds())
}

// write saves the report under test/compat/out and returns its path.
func (r *Report) write(dir, name string) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	p := filepath.Join(dir, name+".md")
	return p, os.WriteFile(p, []byte(r.Markdown()), 0o644)
}

// Summary is the console summary printed after the run.
func (r *Report) Summary() string {
	var b strings.Builder
	for _, res := range r.Results {
		fmt.Fprintf(&b, "%-14s %-6s %s\n", res.Status, res.ID, res.Title)
	}
	n := r.counts()
	fmt.Fprintf(&b, "\n%d pass, %d fail, %d harness error, %d skipped\n", n[Pass], n[Fail], n[Harness], n[Skipped])
	return b.String()
}
