//go:build compat

package compat

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// askAll makes every permission request pending instead of allowed (sessions created through the API have no rules).
var askAll = []map[string]string{{"action": "*", "resource": "*", "effect": "ask"}}

// getJSON GETs path and decodes the response into v; a non-200 status is an error.
func (h *H) getJSON(path string, v any) error {
	s, b, err := h.api("GET", path, nil)
	if err != nil {
		return err
	}
	if s != 200 {
		return fmt.Errorf("GET %s: %d %s", path, s, b)
	}
	return json.Unmarshal(b, v)
}

func (h *H) do(method, path string, body any) ([]byte, error) {
	s, b, err := h.api(method, path, body)
	if err != nil {
		return nil, err
	}
	if s < 200 || s > 299 {
		return b, fmt.Errorf("%s %s: %d %s", method, path, s, b)
	}
	return b, nil
}

// createSession creates a session at dir with "ask" permissions and the mock model.
func (h *H) createSession(title, parent, dir string) (string, error) {
	body := map[string]any{"title": title, "location": map[string]string{"directory": dir}, "permissions": askAll,
		"model": map[string]string{"id": "ok", "providerID": "mock"}}
	if parent != "" {
		body["parentID"] = parent
	}
	b, err := h.do("POST", "/api/session", body)
	if err != nil {
		return "", err
	}
	var r struct {
		Data struct{ ID string } `json:"data"`
	}
	if err := json.Unmarshal(b, &r); err != nil || r.Data.ID == "" {
		return "", fmt.Errorf("create session: unexpected response %s", b)
	}
	return r.Data.ID, nil
}

func (h *H) ask(sid string) (string, error) {
	b, err := h.do("POST", "/api/session/"+sid+"/permission", map[string]any{"action": "bash", "resources": []string{"ls"}, "save": []string{}})
	if err != nil {
		return "", err
	}
	var r struct{ Data struct{ ID string } }
	_ = json.Unmarshal(b, &r)
	return r.Data.ID, nil
}

func (h *H) reply(sid, per string) error {
	_, err := h.do("POST", "/api/session/"+sid+"/permission/"+per+"/reply", map[string]string{"decision": "once"})
	return err
}

func (h *H) form(sid string) (string, error) {
	b, err := h.do("POST", "/api/session/"+sid+"/form", map[string]any{"title": "question",
		"fields": []any{map[string]string{"key": "a", "title": "Answer", "type": "string"}}})
	if err != nil {
		return "", err
	}
	var r struct{ Data struct{ ID string } }
	_ = json.Unmarshal(b, &r)
	return r.Data.ID, nil
}

func (h *H) cancelForm(sid, frm string) error {
	_, err := h.do("DELETE", "/api/session/"+sid+"/form/"+frm, nil)
	return err
}

func (h *H) prompt(sid, text string) error {
	_, err := h.do("POST", "/api/session/"+sid+"/prompt", map[string]string{"text": text})
	return err
}

func (h *H) interrupt(sid string) error {
	_, err := h.do("POST", "/api/session/"+sid+"/interrupt", nil)
	return err
}

func (h *H) rename(sid, title string) error {
	_, err := h.do("PATCH", "/api/session/"+sid, map[string]string{"title": title})
	return err
}

func (h *H) deleteSession(sid string) error {
	_, err := h.do("DELETE", "/api/session/"+sid, nil)
	return err
}

// Session is the part of a session the checks read.
type Session struct {
	ID, ParentID, Title, Outcome string
	Time                         struct{ Busy, Idle, Viewed int64 }
}

func (h *H) session(sid string) (Session, error) {
	var r struct{ Data Session }
	err := h.getJSON("/api/session/"+sid, &r)
	return r.Data, err
}

func (h *H) view(sid string) error {
	s, err := h.session(sid)
	if err != nil {
		return err
	}
	_, err = h.do("POST", "/api/session/"+sid+"/view", map[string]int64{"idle": s.Time.Idle})
	return err
}

func (h *H) active() (map[string]struct{ Type string }, error) {
	var r struct {
		Data map[string]struct{ Type string }
	}
	err := h.getJSON("/api/session/active", &r)
	return r.Data, err
}

func (h *H) running(sid string) bool {
	a, err := h.active()
	_, ok := a[sid]
	return err == nil && ok
}

// waitFor polls cond until it holds or within passes.
func waitFor(within time.Duration, cond func() bool) bool {
	deadline := time.Now().Add(within)
	for time.Now().Before(deadline) {
		if cond() {
			return true
		}
		time.Sleep(50 * time.Millisecond)
	}
	return cond()
}

// waitOutcome waits until the session's last run ended with outcome.
func (h *H) waitOutcome(sid, outcome string, within time.Duration) bool {
	return waitFor(within, func() bool { s, err := h.session(sid); return err == nil && s.Outcome == outcome && !h.running(sid) })
}

// clearPending replies to or cancels every pending request at dir so later checks start clean.
func (h *H) clearPending(dir string) {
	q := "?location[directory]=" + url.QueryEscape(dir)
	var forms struct {
		Data []struct{ ID, SessionID string }
	}
	if h.getJSON("/api/form"+q, &forms) == nil {
		for _, f := range forms.Data {
			_ = h.cancelForm(f.SessionID, f.ID)
		}
	}
	var perms struct {
		Data []struct{ ID, SessionID string }
	}
	if h.getJSON("/api/permission/request"+q, &perms) == nil {
		for _, p := range perms.Data {
			_, _ = h.do("POST", "/api/session/"+p.SessionID+"/permission/"+p.ID+"/reply", map[string]string{"decision": "reject"})
		}
	}
}

// interruptAll stops every running session.
func (h *H) interruptAll() {
	a, _ := h.active()
	for sid := range a {
		_ = h.interrupt(sid)
	}
}

// recordTypes are added to the plugin's allowlist (ocsrc.SSETypes) when recording, to keep the fixture numbering.
var recordTypes = []string{"session.inbox.enqueued", "session.inbox.delivered"}

// Stream is a recorded /api/event connection.
type Stream struct {
	mu     sync.Mutex
	Status int
	Body   string // error body when Status != 200
	Lines  []TimedLine
	done   chan struct{}
	resp   *http.Response
}

type TimedLine struct {
	At   time.Time
	Text string
}

// Event is a decoded data line.
type Event struct {
	ID      string          `json:"id"`
	Created int64           `json:"created"`
	Type    string          `json:"type"`
	Data    json.RawMessage `json:"data"`
}

// openStream connects to /api/event with the given types (raw query values) and records it until Close.
func (h *H) openStream(types []string, header map[string]string) (*Stream, error) {
	d, err := h.disc()
	if err != nil {
		return nil, err
	}
	q := make([]string, 0, len(types))
	for _, t := range types {
		q = append(q, "types="+url.QueryEscape(t))
	}
	req, _ := http.NewRequest("GET", strings.TrimSuffix(d.URL, "/")+"/api/event?"+strings.Join(q, "&"), nil)
	req.SetBasicAuth("opencode", d.Password)
	req.Header.Set("Accept", "text/event-stream")
	for k, v := range header {
		req.Header.Set(k, v)
	}
	resp, err := (&http.Client{}).Do(req)
	if err != nil {
		return nil, err
	}
	s := &Stream{Status: resp.StatusCode, done: make(chan struct{}), resp: resp}
	if resp.StatusCode != 200 {
		b := make([]byte, 400)
		n, _ := resp.Body.Read(b)
		s.Body = string(b[:n])
		resp.Body.Close()
		close(s.done)
		return s, nil
	}
	go func() {
		defer close(s.done)
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 1<<20), 1<<24)
		for sc.Scan() {
			s.mu.Lock()
			s.Lines = append(s.Lines, TimedLine{time.Now(), sc.Text()})
			s.mu.Unlock()
		}
		s.mu.Lock()
		s.Lines = append(s.Lines, TimedLine{time.Now(), "<EOF>"})
		s.mu.Unlock()
	}()
	return s, nil
}

func (s *Stream) Close() {
	if s.resp != nil {
		s.resp.Body.Close()
	}
	<-s.done
}

// Ended reports whether the server closed the stream.
func (s *Stream) Ended() bool {
	select {
	case <-s.done:
		return true
	default:
		return false
	}
}

func (s *Stream) lines() []TimedLine {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]TimedLine(nil), s.Lines...)
}

// Events decodes the data lines received so far.
func (s *Stream) Events() []Event {
	var evs []Event
	for _, l := range s.lines() {
		if strings.HasPrefix(l.Text, "data: ") {
			var e Event
			if json.Unmarshal([]byte(l.Text[6:]), &e) == nil {
				evs = append(evs, e)
			}
		}
	}
	return evs
}

// Raw is the SSE text received so far (data and comment lines with blank separators), as deidentify.py reads it.
func (s *Stream) Raw() string {
	var b strings.Builder
	for _, l := range s.lines() {
		if l.Text != "<EOF>" {
			b.WriteString(l.Text + "\n")
		}
	}
	return b.String()
}

// waitEvents waits until the stream has received at least n data events.
func (s *Stream) waitEvents(n int, within time.Duration) bool {
	return waitFor(within, func() bool { return len(s.Events()) >= n })
}
