//go:build compat

package compat

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

// Mock is a loopback OpenAI-compatible provider. The last user message decides the reply:
//
//	contains FAIL  → HTTP 400 (a provider failure that is not retried)
//	contains PAUSE → stream for about 3 s, then finish
//	contains SLOW  → stream for up to 10 minutes (a long run to interrupt)
//	otherwise      → a short "ok"
//
// Title requests are always rejected, so a session's first run does not add a session.renamed event.
type Mock struct {
	srv *http.Server
	mu  sync.Mutex
	log *os.File
}

var titlePrefixes = []string{"Here is the first message of the conversation", "Here is the conversation so far"}

func startMock(port int, logPath string) (*Mock, error) {
	l, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return nil, err
	}
	lf, err := os.Create(logPath)
	if err != nil {
		return nil, err
	}
	m := &Mock{log: lf}
	m.srv = &http.Server{Handler: http.HandlerFunc(m.serve)}
	go m.srv.Serve(l)
	return m, nil
}

func (m *Mock) Close() {
	_ = m.srv.Close()
	_ = m.log.Close()
}

func (m *Mock) logf(format string, args ...any) {
	m.mu.Lock()
	defer m.mu.Unlock()
	fmt.Fprintf(m.log, "%s "+format+"\n", append([]any{time.Now().Format("15:04:05.000")}, args...)...)
}

func lastUserText(raw []byte) string {
	var body struct {
		Messages []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	_ = json.Unmarshal(raw, &body)
	for i := len(body.Messages) - 1; i >= 0; i-- {
		msg := body.Messages[i]
		if msg.Role != "user" {
			continue
		}
		var s string
		if json.Unmarshal(msg.Content, &s) == nil {
			return s
		}
		var parts []struct {
			Text string `json:"text"`
		}
		_ = json.Unmarshal(msg.Content, &parts)
		var b strings.Builder
		for _, p := range parts {
			b.WriteString(p.Text)
		}
		return b.String()
	}
	return ""
}

func (m *Mock) serve(w http.ResponseWriter, r *http.Request) {
	if r.Method == "GET" {
		m.logf("GET %s", r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"object":"list","data":[{"id":"ok","object":"model"}]}`))
		return
	}
	raw, _ := io.ReadAll(r.Body)
	text := lastUserText(raw)
	short := text
	if len(short) > 50 {
		short = short[:50]
	}
	for _, p := range titlePrefixes {
		if strings.HasPrefix(text, p) {
			m.logf("POST %s title request rejected", r.URL.Path)
			http.Error(w, `{"error":{"message":"titles are disabled in the sandbox","type":"invalid_request_error"}}`, 400)
			return
		}
	}
	m.logf("POST %s %q", r.URL.Path, short)
	if strings.Contains(text, "FAIL") {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(400)
		_, _ = w.Write([]byte(`{"error":{"message":"mock failure","type":"invalid_request_error","code":"mock"}}`))
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	fl, _ := w.(http.Flusher)
	chunk := func(delta map[string]any, finish any) bool {
		b, _ := json.Marshal(map[string]any{
			"id": "chatcmpl-mock", "object": "chat.completion.chunk", "created": time.Now().Unix(), "model": "ok",
			"choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": finish}},
		})
		if _, err := fmt.Fprintf(w, "data: %s\n\n", b); err != nil {
			return false
		}
		if fl != nil {
			fl.Flush()
		}
		return r.Context().Err() == nil
	}
	if !chunk(map[string]any{"role": "assistant", "content": ""}, nil) {
		return
	}
	switch {
	case strings.Contains(text, "SLOW"):
		for range 600 {
			if !chunk(map[string]any{"content": "."}, nil) {
				m.logf("client closed a SLOW stream")
				return
			}
			select {
			case <-r.Context().Done():
				m.logf("client closed a SLOW stream")
				return
			case <-time.After(time.Second):
			}
		}
	case strings.Contains(text, "PAUSE"):
		for range 3 {
			if !chunk(map[string]any{"content": "ok "}, nil) {
				return
			}
			time.Sleep(time.Second)
		}
	default:
		chunk(map[string]any{"content": "ok"}, nil)
	}
	chunk(map[string]any{}, "stop")
	u, _ := json.Marshal(map[string]any{"id": "chatcmpl-mock", "object": "chat.completion.chunk", "created": time.Now().Unix(), "model": "ok",
		"choices": []any{}, "usage": map[string]any{"prompt_tokens": 1, "completion_tokens": 1, "total_tokens": 2}})
	fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", u)
	if fl != nil {
		fl.Flush()
	}
}
