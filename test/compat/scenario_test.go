//go:build compat

package compat

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/DachiChang/tmux-opencode-status/internal/contract"
	"github.com/DachiChang/tmux-opencode-status/internal/ocsrc"
)

// ordered is a JSON object that keeps key order, so recordings de-identify into stable fixtures.
type ordered []kv

type kv struct {
	K string
	V any
}

func (o ordered) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, e := range o {
		if i > 0 {
			b.WriteByte(',')
		}
		k, _ := json.Marshal(e.K)
		v, err := json.Marshal(e.V)
		if err != nil {
			return nil, err
		}
		b.Write(k)
		b.WriteByte(':')
		b.Write(v)
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

// rawSnapshot is one REST snapshot in the shape deidentify.py reads.
type rawSnapshot struct {
	Name        string            `json:"name"`
	Sessions    []json.RawMessage `json:"sessions"`
	Active      json.RawMessage   `json:"active"`
	Permissions []json.RawMessage `json:"permissions"`
	Forms       []json.RawMessage `json:"forms"`
}

// step is a point of the scenario where the tab statuses are known.
type step struct {
	name   string
	want   map[string]contract.Status // role → status
	events int                        // events received when the snapshot was taken
	snap   rawSnapshot
}

func (h *H) rawData(path string) (json.RawMessage, error) {
	var r struct{ Data json.RawMessage }
	if err := h.getJSON(path, &r); err != nil {
		return nil, err
	}
	return r.Data, nil
}

func (h *H) rawList(path string) ([]json.RawMessage, error) {
	var r struct{ Data []json.RawMessage }
	err := h.getJSON(path, &r)
	return r.Data, err
}

func (h *H) takeSnapshot(name string, ids []string) (rawSnapshot, error) {
	time.Sleep(400 * time.Millisecond)
	s := rawSnapshot{Name: name, Sessions: []json.RawMessage{}, Permissions: []json.RawMessage{}, Forms: []json.RawMessage{}}
	for _, id := range ids {
		d, err := h.rawData("/api/session/" + id)
		if err != nil {
			return s, err
		}
		s.Sessions = append(s.Sessions, d)
	}
	var err error
	if s.Active, err = h.rawData("/api/session/active"); err != nil {
		return s, err
	}
	for _, id := range ids {
		p, err := h.rawList("/api/session/" + id + "/permission")
		if err != nil {
			return s, err
		}
		s.Permissions = append(s.Permissions, p...)
		f, err := h.rawList("/api/session/" + id + "/form")
		if err != nil {
			return s, err
		}
		s.Forms = append(s.Forms, f...)
	}
	return s, nil
}

// toSnapshot converts a raw snapshot into the plugin's input.
func toSnapshot(r rawSnapshot) contract.Snapshot {
	s := contract.Snapshot{Running: map[string]bool{}}
	for _, raw := range r.Sessions {
		var x contract.Session
		_ = json.Unmarshal(raw, &x)
		s.Sessions = append(s.Sessions, x)
	}
	var active map[string]json.RawMessage
	_ = json.Unmarshal(r.Active, &active)
	for id := range active {
		s.Running[id] = true
	}
	for _, raw := range r.Permissions {
		var p contract.PermissionRequest
		_ = json.Unmarshal(raw, &p)
		s.Permissions = append(s.Permissions, p)
	}
	for _, raw := range r.Forms {
		var f contract.Form
		_ = json.Unmarshal(raw, &f)
		s.Forms = append(s.Forms, f)
	}
	return s
}

// layerScenario (L3): drive a fixed scenario through the API and check, at every step, the tab status the plugin
// computes from the REST snapshot and from the event stream alone. The recording also feeds the fixtures.
func (h *H) layerScenario(t *testing.T) {
	dir := h.dir("demo")
	_ = os.MkdirAll(dir, 0o755)
	raw := filepath.Join(h.root, "raw")
	_ = os.MkdirAll(raw, 0o755)
	roles := map[string]string{}
	var steps []*step
	var stream *Stream

	h.check(t, "SCN-01", "scenario runs and REST snapshots give the expected tab status", func(c *C) {
		var err error
		stream, err = h.openStream(append(append([]string{}, ocsrc.SSETypes...), recordTypes...), nil)
		if err != nil || stream.Status != 200 {
			c.Harnessf("event stream: %v %+v", err, stream)
		}
		if !stream.waitEvents(1, 3*time.Second) {
			c.Harnessf("no server.connected")
		}
		mk := func(role, parent string) string {
			id, err := h.createSession(role, roles[parent], dir)
			if err != nil {
				c.Harnessf("create %s: %v", role, err)
			}
			roles[role] = id
			return id
		}
		at := func(name string, ids []string, want map[string]contract.Status) {
			s, err := h.takeSnapshot(name, ids)
			if err != nil {
				c.Harnessf("snapshot %s: %v", name, err)
			}
			steps = append(steps, &step{name: name, want: want, events: len(stream.Events()), snap: s})
		}
		must := func(what string, err error) {
			if err != nil {
				c.Harnessf("%s: %v", what, err)
			}
		}
		R, C, G := mk("R", ""), mk("C", "R"), mk("G", "C")
		fam := []string{R, C, G}
		at("01-created", fam, map[string]contract.Status{"R": contract.Idle})
		per, err := h.ask(G)
		must("permission", err)
		at("02-permission-in-grandchild", fam, map[string]contract.Status{"R": contract.WaitingApproval})
		frm, err := h.form(C)
		must("form", err)
		at("03-permission-and-form", fam, map[string]contract.Status{"R": contract.WaitingApproval})
		must("reply", h.reply(G, per))
		at("04-permission-replied-form-open", fam, map[string]contract.Status{"R": contract.WaitingAnswer})
		must("cancel form", h.cancelForm(C, frm))
		at("05-all-resolved", fam, map[string]contract.Status{"R": contract.Idle})

		BAD := mk("BAD", "")
		must("prompt", h.prompt(BAD, "FAIL please"))
		if !h.waitOutcome(BAD, "failed", 20*time.Second) {
			c.Fatalf("a provider failure did not end the run with outcome failed")
		}
		time.Sleep(400 * time.Millisecond)
		OK := mk("OK", "")
		must("prompt", h.prompt(OK, "PAUSE please"))
		if !waitFor(5*time.Second, func() bool { return h.running(OK) }) {
			c.Fatalf("the run did not become active")
		}
		at("06-ok-running", []string{OK}, map[string]contract.Status{"OK": contract.Running})
		if !h.waitOutcome(OK, "succeeded", 20*time.Second) {
			c.Fatalf("the run did not end with outcome succeeded")
		}
		at("07-failed-and-succeeded-unread", []string{R, BAD, OK}, map[string]contract.Status{"BAD": contract.FailedUnread, "OK": contract.FinishedUnread, "R": contract.Idle})
		must("view", h.view(OK))
		at("08-succeeded-viewed", []string{OK}, map[string]contract.Status{"OK": contract.Idle})
		I := mk("I", "")
		must("prompt", h.prompt(I, "SLOW please"))
		if !waitFor(5*time.Second, func() bool { return h.running(I) }) {
			c.Fatalf("the run did not become active")
		}
		time.Sleep(time.Second)
		at("09-running", []string{I}, map[string]contract.Status{"I": contract.Running})
		must("interrupt", h.interrupt(I))
		if !h.waitOutcome(I, "interrupted", 20*time.Second) {
			c.Fatalf("interrupting did not end the run with outcome interrupted")
		}
		at("10-interrupted-unread", []string{I}, map[string]contract.Status{"I": contract.FinishedUnread})
		must("delete", h.deleteSession(BAD))
		time.Sleep(400 * time.Millisecond)
		st, body, _ := h.api("GET", "/api/session/"+BAD, nil)
		time.Sleep(400 * time.Millisecond)
		stream.Close()

		rolesOrdered := ordered{}
		for _, r := range []string{"R", "C", "G", "BAD", "OK", "I"} {
			rolesOrdered = append(rolesOrdered, kv{r, roles[r]})
		}
		snaps := make([]rawSnapshot, 0, len(steps))
		for _, s := range steps {
			snaps = append(snaps, s.snap)
		}
		scn := ordered{{"roots", rolesOrdered}, {"snapshots", snaps}, {"deleted_get", ordered{{"status", st}, {"body", json.RawMessage(body)}}}}
		b, _ := json.Marshal(scn)
		must("write", os.WriteFile(filepath.Join(raw, "scenario.json"), b, 0o600))
		must("write", os.WriteFile(filepath.Join(raw, "scenario.sse"), []byte(stream.Raw()), 0o600))

		for _, s := range steps {
			snap := toSnapshot(s.snap)
			for role, want := range s.want {
				if got := snap.TabStatus(roles[role]); got != want {
					c.Errorf("%s: REST snapshot gives %s = %v, want %v", s.name, role, got, want)
				}
			}
		}
	})
	if len(steps) == 0 {
		return
	}

	h.check(t, "SCN-02", "events alone give the expected tab status at every step", func(c *C) {
		events, err := contract.ParseSSE(strings.NewReader(stream.Raw()))
		if err != nil {
			c.Fatalf("ParseSSE: %v", err)
		}
		if len(events) == 0 || events[0].Type != contract.EventServerConnected {
			c.Fatalf("the stream does not start with server.connected")
		}
		tr := contract.NewTracker()
		i := 0
		for _, s := range steps {
			for ; i < s.events && i < len(events); i++ {
				tr.Apply(events[i])
			}
			for role, want := range s.want {
				if got := tr.TabStatus(roles[role]); got != want {
					c.Errorf("%s: events give %s = %v, want %v", s.name, role, got, want)
				}
			}
		}
	})

	h.check(t, "SCN-03", "event timestamps match REST times", func(c *C) {
		events, _ := contract.ParseSSE(strings.NewReader(stream.Raw()))
		finished, viewed := map[string]int64{}, map[string]int64{}
		for _, e := range events {
			switch e.Type {
			case "session.execution.succeeded", "session.execution.failed", "session.execution.interrupted":
				finished[e.SessionID] = e.Created
			case "session.viewed":
				viewed[e.SessionID] = e.Idle
			}
		}
		checked := 0
		for _, s := range steps {
			for _, x := range toSnapshot(s.snap).Sessions {
				if x.Time.Idle != 0 {
					if got, ok := finished[x.ID]; ok {
						checked++
						if got != x.Time.Idle {
							c.Errorf("%s: finish event created=%d, REST time.idle=%d", s.name, got, x.Time.Idle)
						}
					}
				}
				if x.Time.Viewed != 0 {
					if got, ok := viewed[x.ID]; ok && got != x.Time.Viewed {
						c.Errorf("%s: session.viewed idle=%d, REST time.viewed=%d", s.name, got, x.Time.Viewed)
					}
				}
			}
		}
		if checked == 0 {
			c.Errorf("no finished run to compare")
		}
	})

	h.check(t, "SCN-04", "a deleted session is missing, not idle", func(c *C) {
		events, _ := contract.ParseSSE(strings.NewReader(stream.Raw()))
		tr := contract.NewTracker()
		for _, e := range events {
			tr.Apply(e)
		}
		if !tr.Missing(roles["BAD"]) {
			c.Errorf("after session.deleted the tracker does not mark the tab missing")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		svc, err := (ocsrc.Source{Path: h.discoveryPath()}).Dial(ctx)
		if err != nil {
			c.Fatalf("%v", err)
		}
		if _, err := svc.Session(roles["BAD"]); err == nil || !strings.Contains(err.Error(), contract.ErrSessionNotFound.Error()) {
			c.Errorf("reading the deleted session: %v, want ErrSessionNotFound", err)
		}
	})

	h.check(t, "SCN-05", "a tab family is discovered at every depth, including pending requests", func(c *C) {
		h.clearPending(dir)
		b := map[string]string{}
		for _, r := range [][2]string{{"R", ""}, {"C", "R"}, {"G", "C"}, {"C2", "R"}, {"X", ""}} {
			id, err := h.createSession(r[0], b[r[1]], dir)
			if err != nil {
				c.Harnessf("%v", err)
			}
			b[r[0]] = id
		}
		if _, err := h.ask(b["G"]); err != nil {
			c.Harnessf("%v", err)
		}
		if _, err := h.form(b["C2"]); err != nil {
			c.Harnessf("%v", err)
		}
		time.Sleep(400 * time.Millisecond)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		svc, err := (ocsrc.Source{Path: h.discoveryPath()}).Dial(ctx)
		if err != nil {
			c.Fatalf("%v", err)
		}
		for _, size := range []int{50, 1} {
			snap, err := contract.DiscoverFamily(svc, b["R"], size)
			if err != nil {
				c.Fatalf("DiscoverFamily(page size %d): %v", size, err)
			}
			if got := snap.TabStatus(b["R"]); got != contract.WaitingApproval {
				c.Errorf("page size %d: tab = %v, want WaitingApproval (from the grandchild)", size, got)
			}
			ids := map[string]bool{}
			for _, s := range snap.Sessions {
				ids[s.ID] = true
			}
			for _, r := range []string{"R", "C", "G", "C2"} {
				if !ids[b[r]] {
					c.Errorf("page size %d: family misses %s", size, r)
				}
			}
			if ids[b["X"]] {
				c.Errorf("page size %d: an unrelated session joined the family", size)
			}
		}
		if snap, err := contract.DiscoverFamily(svc, b["C"], 50); err == nil {
			for _, s := range snap.Sessions {
				if s.ID == b["R"] || s.ID == b["C2"] {
					c.Errorf("a descendant tab's family includes its ancestor or sibling")
				}
			}
		}
		if err := h.recordBootstrap(raw, b); err != nil {
			c.Harnessf("record bootstrap: %v", err)
		}
		h.clearPending(dir)
	})

	if h.cfg.Record {
		h.check(t, "REC-01", "write scenario fixtures", func(c *C) {
			out := filepath.Join(h.cfg.RepoRoot, "testdata", "opencode")
			cmd := exec.Command("python3", filepath.Join(h.cfg.RepoRoot, "scripts", "contract", "deidentify.py"),
				filepath.Join(raw, "scenario.json"), filepath.Join(raw, "scenario.sse"), filepath.Join(raw, "bootstrap.json"), out)
			if b, err := cmd.CombinedOutput(); err != nil {
				c.Fatalf("deidentify.py: %v\n%s", err, b)
			} else {
				c.Logf("%s", strings.TrimSpace(string(b)))
			}
			if h.cfg.OpencodeBin == "" {
				if err := os.WriteFile(filepath.Join(out, "BASELINE"), []byte(h.ocVersion+"\n"), 0o644); err != nil {
					c.Fatalf("%v", err)
				}
			}
		})
	}
}

// recordBootstrap saves the discovery data of family b in the shape deidentify.py reads.
func (h *H) recordBootstrap(raw string, b map[string]string) error {
	dir := h.dir("demo")
	order := []string{"R", "C", "G", "C2", "X"}
	roots := ordered{}
	get, children, perm, form := ordered{}, ordered{}, ordered{}, ordered{}
	for _, r := range order {
		id := b[r]
		roots = append(roots, kv{r, id})
		for _, x := range []struct {
			o    *ordered
			path string
		}{{&get, "/api/session/" + id}, {&children, "/api/session?parentID=" + id}, {&perm, "/api/session/" + id + "/permission"}, {&form, "/api/session/" + id + "/form"}} {
			_, body, err := h.api("GET", x.path, nil)
			if err != nil {
				return err
			}
			*x.o = append(*x.o, kv{id, json.RawMessage(body)})
		}
	}
	loc := "?location[directory]=" + url.QueryEscape(dir)
	get1 := func(p string) (json.RawMessage, error) { _, body, err := h.api("GET", p, nil); return body, err }
	pbl, _ := get1("/api/permission/request" + loc)
	pdl, _ := get1("/api/permission/request")
	fbl, _ := get1("/api/form" + loc)
	st, mbody, _ := h.api("GET", "/api/session/ses_d9bb00000000ffeAAAAAAAAAAAAA", nil)
	var pages []json.RawMessage
	cursor := ""
	for range 10 {
		q := "/api/session?parentID=" + b["R"] + "&limit=1"
		if cursor != "" {
			q += "&cursor=" + url.QueryEscape(cursor)
		}
		body, err := get1(q)
		if err != nil {
			return err
		}
		pages = append(pages, body)
		var p struct{ Cursor struct{ Next *string } }
		_ = json.Unmarshal(body, &p)
		if p.Cursor.Next == nil {
			break
		}
		cursor = *p.Cursor.Next
	}
	out := ordered{{"dir", dir}, {"roots", roots}, {"get", get}, {"children", children}, {"permission", perm}, {"form", form},
		{"permission_by_location", pbl}, {"permission_default_location", pdl}, {"form_by_location", fbl},
		{"missing", ordered{{"status", st}, {"body", json.RawMessage(mbody)}}}, {"children_paged", pages}}
	data, err := json.Marshal(out)
	if err != nil {
		return fmt.Errorf("marshal bootstrap: %w", err)
	}
	return os.WriteFile(filepath.Join(raw, "bootstrap.json"), data, 0o600)
}
