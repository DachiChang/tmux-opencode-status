//go:build compat

package compat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/DachiChang/tmux-opencode-status/internal/contract"
	"github.com/DachiChang/tmux-opencode-status/internal/ocsrc"
)

// layerAPI (L2): the plugin can find the service, authenticate, read sessions, families, active runs, pending
// requests, and receive the events it needs.
func (h *H) layerAPI(t *testing.T) {
	dir := h.dir("api")
	_ = os.MkdirAll(dir, 0o755)
	dial := func(c *C) ocsrc.Service {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		svc, err := (ocsrc.Source{Path: h.discoveryPath()}).Dial(ctx)
		if err != nil {
			c.Fatalf("plugin client: %v", err)
		}
		return svc
	}

	h.check(t, "API-01", "discovery file fields and permissions", func(c *C) {
		fi, err := os.Stat(h.discoveryPath())
		if err != nil {
			c.Fatalf("%v", err)
		}
		if m := fi.Mode().Perm(); m != 0o600 {
			c.Errorf("service.json mode %o, want 600", m)
		}
		var raw map[string]any
		b, _ := os.ReadFile(h.discoveryPath())
		if err := json.Unmarshal(b, &raw); err != nil {
			c.Fatalf("service.json: %v", err)
		}
		for _, k := range []string{"id", "password", "pid", "url", "version"} {
			if raw[k] == nil || raw[k] == "" {
				c.Errorf("service.json has no %q", k)
			}
		}
	})

	h.check(t, "API-02", "service identity matches discovery", func(c *C) {
		d, _ := h.disc()
		var info struct {
			PID     int    `json:"pid"`
			Version string `json:"version"`
		}
		if err := h.getJSON("/api/info", &info); err != nil {
			c.Fatalf("%v", err)
		}
		if info.PID != d.PID || info.Version != d.Version {
			c.Errorf("/api/info pid=%d version=%q, discovery pid=%d version=%q", info.PID, info.Version, d.PID, d.Version)
		}
	})

	h.check(t, "API-03", "HTTP Basic authentication", func(c *C) {
		d, _ := h.disc()
		cases := []struct {
			name     string
			auth     bool
			user, pw string
			header   map[string]string
			path     string
			wantCode int
		}{
			{"no credentials", false, "", "", nil, "/api/info", 401},
			{"bearer", false, "", "", map[string]string{"Authorization": "Bearer " + d.Password}, "/api/info", 401},
			{"blank user", true, "", d.Password, nil, "/api/info", 401},
			{"wrong user", true, "bob", d.Password, nil, "/api/info", 401},
			{"wrong password", true, "opencode", "x", nil, "/api/info", 401},
			{"valid", true, "opencode", d.Password, nil, "/api/info", 200},
			{"/openapi.json without credentials", false, "", "", nil, "/openapi.json", 401},
		}
		for _, k := range cases {
			s, _, err := h.apiAs("GET", k.path, nil, k.auth, k.user, k.pw, k.header)
			if err != nil {
				c.Fatalf("%s: %v", k.name, err)
			}
			if s != k.wantCode {
				c.Errorf("%s: status %d, want %d", k.name, s, k.wantCode)
			}
		}
	})

	h.check(t, "API-04", "session read and missing session", func(c *C) {
		svc := dial(c)
		root, err := h.createSession("api-root", "", dir)
		if err != nil {
			c.Harnessf("create session: %v", err)
		}
		child, _ := h.createSession("api-child", root, dir)
		s, err := svc.Session(child)
		if err != nil {
			c.Fatalf("Session: %v", err)
		}
		if s.ID != child || s.ParentID != root || s.Title != "api-child" {
			c.Errorf("Session(%s) = id %q parent %q title %q", child, s.ID, s.ParentID, s.Title)
		}
		const missing = "ses_d9bb00000000ffeAAAAAAAAAAAAA"
		if _, err := svc.Session(missing); !errors.Is(err, contract.ErrSessionNotFound) {
			c.Errorf("Session(missing) error = %v, want ErrSessionNotFound", err)
		}
		st, body, _ := h.api("GET", "/api/session/"+missing, nil)
		if st != 404 || !strings.Contains(string(body), "SessionNotFoundError") {
			c.Errorf("GET missing session: %d %s", st, body)
		}
	})

	h.check(t, "API-05", "descendant pages", func(c *C) {
		root, err := h.createSession("page-root", "", dir)
		if err != nil {
			c.Harnessf("%v", err)
		}
		for i := range 52 {
			if _, err := h.createSession(fmt.Sprintf("k%d", i), root, dir); err != nil {
				c.Harnessf("%v", err)
			}
		}
		type page struct {
			Data   []json.RawMessage      `json:"data"`
			Cursor struct{ Next *string } `json:"cursor"`
		}
		var p1, p2, p3 page
		if err := h.getJSON("/api/session?parentID="+root, &p1); err != nil {
			c.Fatalf("%v", err)
		}
		if len(p1.Data) != 50 || p1.Cursor.Next == nil {
			c.Fatalf("default page: %d items, next=%v; want 50 and a next cursor", len(p1.Data), p1.Cursor.Next != nil)
		}
		_ = h.getJSON("/api/session?parentID="+root+"&cursor="+url.QueryEscape(*p1.Cursor.Next), &p2)
		if len(p2.Data) != 2 {
			c.Errorf("second page: %d items, want 2", len(p2.Data))
		}
		if p2.Cursor.Next != nil {
			_ = h.getJSON("/api/session?parentID="+root+"&cursor="+url.QueryEscape(*p2.Cursor.Next), &p3)
			if len(p3.Data) != 0 || p3.Cursor.Next != nil {
				c.Errorf("page after the last: %d items, next=%v", len(p3.Data), p3.Cursor.Next != nil)
			}
		}
		if s, _, _ := h.api("GET", "/api/session?parentID="+root+"&limit=0", nil); s != 400 {
			c.Errorf("limit=0: status %d, want 400", s)
		}
		// The plugin's own walk finds every member, page by page.
		snap, err := contract.DiscoverFamily(dial(c), root, 50)
		if err != nil {
			c.Fatalf("DiscoverFamily: %v", err)
		}
		if len(snap.Sessions) != 53 {
			c.Errorf("DiscoverFamily found %d members, want 53", len(snap.Sessions))
		}
	})

	h.check(t, "API-06", "active runs", func(c *C) {
		svc := dial(c)
		sid, err := h.createSession("api-run", "", dir)
		if err != nil {
			c.Harnessf("%v", err)
		}
		if err := h.prompt(sid, "PAUSE active"); err != nil {
			c.Harnessf("prompt: %v", err)
		}
		if !waitFor(5*time.Second, func() bool { a, _ := svc.Active(); return a[sid] }) {
			raw, _, _ := h.api("GET", "/api/session/active", nil)
			c.Fatalf("a running session is not in the plugin's active set (raw: %v)", raw)
		}
		var raw struct {
			Data map[string]struct{ Type string }
		}
		_ = h.getJSON("/api/session/active", &raw)
		if raw.Data[sid].Type != "running" {
			c.Errorf("active entry type %q, want running", raw.Data[sid].Type)
		}
		if !h.waitOutcome(sid, "succeeded", 20*time.Second) {
			c.Harnessf("the mock run did not finish")
		}
		if a, _ := svc.Active(); a[sid] {
			c.Errorf("a finished session is still active")
		}
	})

	h.check(t, "API-07", "pending approvals and questions per session", func(c *C) {
		svc := dial(c)
		other := h.dir("api-other")
		_ = os.MkdirAll(other, 0o755)
		a, _ := h.createSession("perm", "", other)
		b, _ := h.createSession("form", "", other)
		if _, err := h.ask(a); err != nil {
			c.Harnessf("%v", err)
		}
		if _, err := h.form(b); err != nil {
			c.Harnessf("%v", err)
		}
		if p, err := svc.Permissions(a); err != nil || len(p) != 1 || p[0].SessionID != a {
			c.Errorf("Permissions(%s) = %v, %v", a, p, err)
		}
		if f, err := svc.Forms(b); err != nil || len(f) != 1 || f[0].SessionID != b {
			c.Errorf("Forms(%s) = %v, %v", b, f, err)
		}
		h.clearPending(other)
	})

	h.check(t, "API-08", "event stream handshake and type filter", func(c *C) {
		bad, err := h.openStream([]string{"bogus.type"}, nil)
		if err != nil {
			c.Fatalf("%v", err)
		}
		if bad.Status != 400 {
			c.Errorf("unknown event type: status %d, want 400", bad.Status)
		}
		s, err := h.openStream(ocsrc.SSETypes, nil)
		if err != nil {
			c.Fatalf("%v", err)
		}
		defer s.Close()
		if s.Status != 200 {
			c.Fatalf("plugin allowlist rejected: %d %s", s.Status, s.Body)
		}
		if !waitFor(3*time.Second, func() bool { return strings.Contains(s.Raw(), ": heartbeat") && len(s.Events()) >= 1 }) {
			c.Fatalf("no server.connected and heartbeat within 3 s: %q", s.Raw())
		}
		ev := s.Events()[0]
		var data struct{ Stream string }
		_ = json.Unmarshal(ev.Data, &data)
		if ev.Type != contract.EventServerConnected || data.Stream == "" {
			c.Errorf("first event %s %s, want server.connected with data.stream", ev.Type, ev.Data)
		}
	})

	h.check(t, "API-09", "heartbeat interval", func(c *C) {
		s, err := h.openStream(ocsrc.SSETypes, nil)
		if err != nil || s.Status != 200 {
			c.Fatalf("stream: %v", err)
		}
		defer s.Close()
		beats := func() []time.Time {
			var at []time.Time
			for _, l := range s.lines() {
				if l.Text == ": heartbeat" {
					at = append(at, l.At)
				}
			}
			return at
		}
		if !waitFor(20*time.Second, func() bool { return len(beats()) >= 2 }) {
			c.Fatalf("no second heartbeat within 20 s")
		}
		gap := beats()[1].Sub(beats()[0])
		c.Logf("heartbeat gap %v", gap.Round(10*time.Millisecond))
		if gap < 13*time.Second || gap > 17*time.Second {
			c.Errorf("heartbeat gap %v, want about 15 s (the plugin's silence timeout relies on it)", gap)
		}
	})

	h.check(t, "API-10", "reconnecting does not replay missed events", func(c *C) {
		s, err := h.openStream(ocsrc.SSETypes, nil)
		if err != nil || s.Status != 200 {
			c.Fatalf("stream: %v", err)
		}
		_, _ = h.createSession("before-disconnect", "", dir)
		if !waitFor(3*time.Second, func() bool { return len(s.Events()) >= 2 }) {
			c.Fatalf("no session.created event")
		}
		last := s.Events()[len(s.Events())-1].ID
		s.Close()
		_, _ = h.createSession("while-disconnected", "", dir)
		s2, err := h.openStream(ocsrc.SSETypes, map[string]string{"Last-Event-ID": last})
		if err != nil {
			c.Fatalf("%v", err)
		}
		defer s2.Close()
		time.Sleep(1500 * time.Millisecond)
		for _, e := range s2.Events() {
			if e.Type == "session.created" {
				c.Errorf("an event from the disconnected period was replayed: %s", e.Data)
			}
		}
	})

	h.check(t, "API-11", "execution events reach the plugin's stream", func(c *C) {
		svc := dial(c)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		got := make(chan contract.Event, 64)
		go func() {
			_ = svc.Stream(ctx, func(e contract.Event) error { got <- e; return nil })
		}()
		time.Sleep(500 * time.Millisecond)
		sid, _ := h.createSession("stream", "", dir)
		_ = h.prompt(sid, "hello")
		want := map[string]bool{"session.created": false, "session.execution.started": false, "session.execution.succeeded": false}
		deadline := time.After(15 * time.Second)
		for {
			select {
			case e := <-got:
				if e.SessionID == sid {
					if _, ok := want[e.Type]; ok {
						want[e.Type] = true
					}
				}
			case <-deadline:
				c.Fatalf("events seen for the session: %v", want)
			}
			done := true
			for _, v := range want {
				done = done && v
			}
			if done {
				return
			}
		}
	})
}
