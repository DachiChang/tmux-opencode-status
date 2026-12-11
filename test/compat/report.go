//go:build compat

package compat

import (
	"fmt"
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
)

// Result records one check.
type Result struct {
	ID, Title string
	Status    Status
	Details   []string
}

// Report collects results in run order for the console summary.
type Report struct {
	mu      sync.Mutex
	Header  []string
	Results []*Result
	Started time.Time
}

func (r *Report) add(res *Result) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.Results = append(r.Results, res)
}

// C is the context of one running check. Errorf and Fatalf report a contract failure; Harnessf reports that
// the suite could not set up or drive OpenCode or tmux, so the contract was not evaluated.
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
	c.res.Details = append(c.res.Details, msg)
	c.res.Status = Harness
	c.T.Errorf("HARNESS ERROR: %s", msg)
	c.T.FailNow()
}

// Logf adds a detail line without changing the status.
func (c *C) Logf(format string, args ...any) {
	c.T.Helper()
	c.T.Logf(format, args...)
}

// Timed fails the check when a measured latency exceeds its target.
func (c *C) Timed(situation string, d, target time.Duration) {
	c.T.Helper()
	c.T.Logf("%s: %v (target %v)", situation, d.Round(10*time.Millisecond), target)
	if d > target {
		c.Errorf("%s took %v, target %v", situation, d.Round(10*time.Millisecond), target)
	}
}

// check runs one check as a subtest and records its result.
func (h *H) check(t *testing.T, id, title string, fn func(c *C)) {
	t.Helper()
	res := &Result{ID: id, Title: title, Status: Pass}
	h.report.add(res)
	t.Run(id+"_"+strings.ReplaceAll(title, " ", "_"), func(t *testing.T) {
		fn(&C{T: t, h: h, res: res})
	})
}

func (r *Report) counts() map[Status]int {
	n := map[Status]int{}
	for _, res := range r.Results {
		n[res.Status]++
	}
	return n
}

// Passed reports whether every check passed.
func (r *Report) Passed() bool {
	n := r.counts()
	return len(r.Results) > 0 && n[Fail] == 0 && n[Harness] == 0
}

// Summary is printed after the run: every check, then the details of the ones that did not pass.
func (r *Report) Summary() string {
	var b strings.Builder
	b.WriteString("\n")
	for _, l := range r.Header {
		b.WriteString(l + "\n")
	}
	b.WriteString("\n")
	for _, res := range r.Results {
		fmt.Fprintf(&b, "%-14s %-7s %s\n", res.Status, res.ID, res.Title)
	}
	for _, res := range r.Results {
		if res.Status != Pass {
			fmt.Fprintf(&b, "\n--- %s %s (%s)\n%s\n", res.ID, res.Title, res.Status, strings.Join(res.Details, "\n"))
		}
	}
	n := r.counts()
	fmt.Fprintf(&b, "\n%d pass, %d fail, %d harness error in %v\n", n[Pass], n[Fail], n[Harness], time.Since(r.Started).Round(time.Second))
	return b.String()
}
