//go:build compat

package compat

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// ti runs tmux against the observed server (where TUIs run and the daemon publishes the sidebar). The harness calls
// the real binary directly; only the daemon and shells go through the sandbox bin directory.
func (h *H) ti(args ...string) (string, error) {
	cmd := exec.Command(h.cfg.TmuxBin, append([]string{"-S", h.in, "-f", "/dev/null"}, args...)...)
	cmd.Env = h.env
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// to runs tmux against the outer server whose panes host real clients of the observed server.
func (h *H) to(args ...string) (string, error) {
	cmd := exec.Command(h.cfg.TmuxBin, append([]string{"-S", h.out, "-f", "/dev/null"}, args...)...)
	cmd.Env = h.env
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func (h *H) tiq(args ...string) string { s, _ := h.ti(args...); return strings.TrimSpace(s) }

// startTmux starts the observed server. Shells are non-login zsh with an empty startup file, so PATH keeps the
// sandbox bin directory first (a login shell would run path_helper and reorder it).
func (h *H) startTmux() error {
	if out, err := h.ti("new-session", "-d", "-s", "main", "-x", "200", "-y", "50", "-c", h.work); err != nil {
		return fmt.Errorf("tmux new-session: %v: %s", err, out)
	}
	for _, args := range [][]string{
		{"set", "-g", "default-shell", "/bin/zsh"},
		{"set", "-g", "default-command", "/bin/zsh"},
		{"set", "-g", "history-limit", "2000"},
	} {
		if out, err := h.ti(args...); err != nil {
			return fmt.Errorf("tmux %v: %v: %s", args, err, out)
		}
	}
	for _, opt := range []string{"side-status", "side-status-width", "side-status-format"} {
		if out, err := h.ti("show-options", "-gv", opt); err != nil {
			return fmt.Errorf("%s does not support %s (requires tmux with native side-status): %s", h.tmuxVersion, opt, strings.TrimSpace(out))
		}
	}
	return nil
}

// startDaemon starts the plugin the way the TPM entry script does; it finds tabs.json and service.json through the
// sandbox XDG directories on its own.
func (h *H) startDaemon() error {
	cmd := exec.Command(h.plugin, "start", "-S", h.in, "-show")
	cmd.Env = h.env
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("plugin start: %v: %s", err, out)
	}
	if !waitFor(5*time.Second, func() bool { return strings.Contains(h.layout(), "OPENCODE") }) {
		return fmt.Errorf("the plugin did not publish a sidebar within 5 s")
	}
	return nil
}

func (h *H) stopDaemon() error {
	cmd := exec.Command(h.plugin, "stop", "-S", h.in)
	cmd.Env = h.env
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("plugin stop: %v: %s", err, out)
	}
	return nil
}

// daemonPID returns the running daemon for the observed server.
func (h *H) daemonPID() int {
	out, _ := exec.Command("pgrep", "-f", h.plugin+" run -S "+h.in).Output()
	f := strings.Fields(string(out))
	if len(f) == 0 {
		return 0
	}
	p, _ := strconv.Atoi(f[0])
	return p
}

var styleRe = regexp.MustCompile(`#\[[^\]]*\]`)

// layout is the published sidebar text without tmux style sequences.
func (h *H) layout() string {
	return strings.ReplaceAll(styleRe.ReplaceAllString(h.tiq("show-options", "-gqv", "@tos_layout_main"), ""), "##", "#")
}

// summary is the first row of the sidebar (title and counts).
func (h *H) summary() string {
	l := strings.SplitN(h.layout(), "\n", 2)[0]
	return strings.TrimSpace(l)
}

// Row is one tab row of a group.
type Row struct{ Sym, Title string }

var (
	rowRe    = regexp.MustCompile(`^  (\S) (.*?)\s*$`)
	headerRe = regexp.MustCompile(`^ ▎(.*?)(\s{2,}\S+)?\s*$`) // " ▎<label>   <counts>"
)

// group returns the rows of the group labelled label, and whether the group is shown. A group without tabs has the
// single row "No tabs". The header's trailing status counts (for example "?1") are not part of the label.
func (h *H) group(label string) ([]Row, bool) {
	lines := strings.Split(h.layout(), "\n")
	for i, l := range lines {
		m := headerRe.FindStringSubmatch(l)
		if m == nil || m[1] != label {
			continue
		}
		var rows []Row
		for _, r := range lines[i+1:] {
			if strings.TrimSpace(r) == "" || strings.Contains(r, "▎") {
				break
			}
			if m := rowRe.FindStringSubmatch(r); m != nil {
				rows = append(rows, Row{m[1], m[2]})
			} else if strings.TrimSpace(r) == "No tabs" {
				rows = append(rows, Row{"", "No tabs"})
			}
		}
		return rows, true
	}
	return nil, false
}

// sym is the status symbol of the tab titled title in group label ("" when absent).
func (h *H) sym(label, title string) string {
	rows, _ := h.group(label)
	for _, r := range rows {
		if r.Title == title {
			return r.Sym
		}
	}
	return ""
}

// until polls cond every 20 ms and returns how long it took to hold, or false after within.
func until(within time.Duration, cond func() bool) (time.Duration, bool) {
	start := time.Now()
	for {
		if cond() {
			return time.Since(start), true
		}
		if time.Since(start) > within {
			return time.Since(start), false
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// window opens a shell window in dir and returns its pane ID.
func (h *H) window(name, dir string) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	out, err := h.ti("new-window", "-d", "-P", "-F", "#{pane_id}", "-n", name, "-c", dir)
	if err != nil {
		return "", fmt.Errorf("new-window: %v: %s", err, out)
	}
	pane := strings.TrimSpace(out)
	if !waitFor(5*time.Second, func() bool { return h.paneCmd(pane) == "zsh" }) {
		return pane, fmt.Errorf("shell in %s did not start", pane)
	}
	time.Sleep(200 * time.Millisecond)
	return pane, nil
}

// typeLine types a command line into a shell pane.
func (h *H) typeLine(pane, line string) {
	_, _ = h.ti("send-keys", "-t", pane, "-l", line)
	_, _ = h.ti("send-keys", "-t", pane, "Enter")
}

func (h *H) keys(pane string, keys ...string) {
	_, _ = h.ti(append([]string{"send-keys", "-t", pane}, keys...)...)
}

func (h *H) literal(pane, text string) { _, _ = h.ti("send-keys", "-t", pane, "-l", text) }

func (h *H) hexKeys(pane string, bytes ...string) {
	_, _ = h.ti(append([]string{"send-keys", "-t", pane, "-H"}, bytes...)...)
}

func (h *H) paneCmd(pane string) string {
	return h.tiq("display", "-p", "-t", pane, "#{pane_current_command}")
}

func (h *H) altOn(pane string) bool {
	return h.tiq("display", "-p", "-t", pane, "#{alternate_on}") == "1"
}

func (h *H) panePath(pane string) string {
	return h.tiq("display", "-p", "-t", pane, "#{pane_current_path}")
}

func (h *H) capture(pane string) string { return h.tiq("capture-pane", "-p", "-t", pane) }

func (h *H) kill(pane string) { _, _ = h.ti("kill-window", "-t", pane) }

// fgLeader is the foreground process group leader of the pane's terminal.
func (h *H) fgLeader(pane string) int {
	pid := h.tiq("display", "-p", "-t", pane, "#{pane_pid}")
	out, _ := exec.Command("ps", "-o", "tpgid=", "-p", pid).Output()
	n, _ := strconv.Atoi(strings.TrimSpace(string(out)))
	return n
}

// fgCwd is the working directory of the foreground process group leader, as lsof reports it.
func (h *H) fgCwd(pane string) string {
	pg := h.fgLeader(pane)
	if pg <= 0 {
		return ""
	}
	out, _ := exec.Command("lsof", "-a", "-p", strconv.Itoa(pg), "-d", "cwd", "-Fn").Output()
	for _, l := range strings.Split(string(out), "\n") {
		if strings.HasPrefix(l, "n") {
			return l[1:]
		}
	}
	return ""
}

// startTUI types `opencode <args>` into a new window in dir and waits until the TUI is on the alternate screen
// and has drawn its first frame.
func (h *H) startTUI(name, dir, args string) (string, error) {
	pane, err := h.window(name, dir)
	if err != nil {
		return pane, err
	}
	h.typeLine(pane, strings.TrimSpace("opencode "+args))
	if !waitFor(15*time.Second, func() bool { return h.altOn(pane) && h.paneCmd(pane) == "opencode" }) {
		return pane, fmt.Errorf("`opencode %s` did not start a TUI on the alternate screen within 15 s; screen:\n%s", args, h.capture(pane))
	}
	if !waitFor(10*time.Second, func() bool { return strings.TrimSpace(h.capture(pane)) != "" }) {
		return pane, fmt.Errorf("the TUI in %s drew nothing within 10 s", pane)
	}
	time.Sleep(time.Second)
	return pane, nil
}

// Client is a real tmux client of the observed server, attached from a pane of the outer server.
type Client struct {
	Pane, Session, TTY string
}

// attachClients attaches one real client per size. Each client runs in its own outer session of that size and
// attaches to its own grouped session of the observed server, so window sizes do not interfere.
func (h *H) attachClients(sizes [][2]int) ([]Client, error) {
	var cs []Client
	for i, sz := range sizes {
		sess := fmt.Sprintf("c%d", i+1)
		if out, err := h.ti("new-session", "-d", "-t", "main", "-s", sess); err != nil {
			return nil, fmt.Errorf("grouped session: %v: %s", err, out)
		}
		attach := fmt.Sprintf("TMUX= %s -S %s -f /dev/null attach -t %s", h.cfg.TmuxBin, h.in, sess)
		out, err := h.to("new-session", "-d", "-P", "-F", "#{pane_id}", "-s", "o"+sess, "-x", strconv.Itoa(sz[0]), "-y", strconv.Itoa(sz[1]), attach)
		if err != nil {
			return nil, fmt.Errorf("attach client: %v: %s", err, out)
		}
		_, _ = h.to("set", "-g", "status", "off")
		pane := strings.TrimSpace(out)
		tty, _ := h.to("display", "-p", "-t", pane, "#{pane_tty}")
		cs = append(cs, Client{Pane: pane, Session: sess, TTY: strings.TrimSpace(tty)})
	}
	if !waitFor(5*time.Second, func() bool { return len(strings.Fields(h.tiq("list-clients", "-F", "#{client_name}"))) >= len(sizes) }) {
		return cs, fmt.Errorf("clients did not attach")
	}
	return cs, nil
}

// screen is what a real client shows.
func (h *H) screen(c Client) string { s, _ := h.to("capture-pane", "-p", "-t", c.Pane); return s }

// sidebarOf is the left `width` cells of a client's screen.
func sidebarOf(screen string, width int) string {
	var out []string
	for _, l := range strings.Split(screen, "\n") {
		r := []rune(l)
		if len(r) > width {
			r = r[:width]
		}
		out = append(out, strings.TrimRight(string(r), " "))
	}
	return strings.Join(out, "\n")
}

// click sends an SGR mouse left-button press and release to a client (1-based column x, row y).
func (h *H) click(c Client, x, y int) {
	_, _ = h.to("send-keys", "-t", c.Pane, "-l", fmt.Sprintf("\x1b[<0;%d;%dM\x1b[<0;%d;%dm", x, y, x, y))
}

// where is the session, window and pane a client is in.
func (h *H) where(c Client) string {
	for _, l := range strings.Split(h.tiq("list-clients", "-F", "#{client_tty} #{session_name} #{window_id} #{pane_id}"), "\n") {
		f := strings.Fields(l)
		if len(f) == 4 && f[0] == c.TTY {
			return f[1] + " " + f[2] + " " + f[3]
		}
	}
	return ""
}

func (h *H) dir(parts ...string) string { return filepath.Join(append([]string{h.work}, parts...)...) }
