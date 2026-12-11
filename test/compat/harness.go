//go:build compat

// Package compat is the compatibility suite: it runs the plugin against a real OpenCode release and the local tmux
// in an isolated sandbox and checks the behavior the plugin relies on (docs/contracts/opencode.md).
//
// Run it with scripts/compat.sh. Configuration comes from environment variables so that `go test -tags compat ./...`
// also works:
//
//	TOS_OPENCODE_VERSION  OpenCode release to download (default: testdata/opencode/BASELINE)
//	TOS_OPENCODE_BIN      use this opencode binary instead of downloading
//	TOS_TMUX_BIN          tmux binary (default: tmux on PATH)
//	TOS_COMPAT_RECORD=1   rewrite the regression fixtures from this run
//	TOS_COMPAT_SHORT=1    skip the slow checks
//	TOS_COMPAT_KEEP=1     keep the sandbox directory after the run
package compat

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// UserServicePort is the default port of the user's own service on the latest channel; the sandbox never uses it.
const UserServicePort = 49374

// Config is read from the environment.
type Config struct {
	OpencodeVersion string
	OpencodeBin     string
	TmuxBin         string
	Record, Short   bool
	Keep            bool
	RepoRoot        string
}

func loadConfig() (Config, error) {
	wd, _ := os.Getwd()
	root, _ := filepath.Abs(filepath.Join(wd, "..", ".."))
	c := Config{
		OpencodeVersion: strings.TrimPrefix(strings.TrimSpace(os.Getenv("TOS_OPENCODE_VERSION")), "v"),
		OpencodeBin:     os.Getenv("TOS_OPENCODE_BIN"),
		TmuxBin:         os.Getenv("TOS_TMUX_BIN"),
		Record:          os.Getenv("TOS_COMPAT_RECORD") == "1",
		Short:           os.Getenv("TOS_COMPAT_SHORT") == "1",
		Keep:            os.Getenv("TOS_COMPAT_KEEP") == "1",
		RepoRoot:        root,
	}
	if c.OpencodeVersion == "" && c.OpencodeBin == "" {
		b, err := os.ReadFile(filepath.Join(root, "testdata", "opencode", "BASELINE"))
		if err != nil {
			return c, fmt.Errorf("TOS_OPENCODE_VERSION is not set and the baseline is unreadable: %w", err)
		}
		c.OpencodeVersion = strings.TrimSpace(string(b))
	}
	if c.TmuxBin == "" {
		p, err := exec.LookPath("tmux")
		if err != nil {
			return c, errors.New("tmux not found on PATH; set TOS_TMUX_BIN")
		}
		c.TmuxBin = p
	}
	return c, nil
}

// H is the sandbox shared by all checks.
type H struct {
	cfg                                           Config
	root                                          string
	home, state, config, data, cache, run, work   string
	bin                                           string // first on PATH inside the sandbox: opencode and tmux
	opencode, tmux                                string
	svcPort, mockPort                             int
	env                                           []string
	ocVersion, tmuxVersion, pluginCommit, pluginV string
	plugin                                        string
	in, out                                       string // tmux socket paths: observed server and the server hosting real clients
	mock                                          *Mock
	report                                        *Report
}

func (h *H) discoveryPath() string { return filepath.Join(h.state, "opencode", "service.json") }
func (h *H) tabsPath() string {
	return filepath.Join(h.state, "opencode", "latest", "tui", "tabs.json")
}
func (h *H) cliConfigPath() string { return filepath.Join(h.config, "opencode", "cli.json") }

// setup builds the sandbox. Errors are harness errors: no contract was evaluated.
func setup(cfg Config, report *Report) (*H, error) {
	h := &H{cfg: cfg, report: report}
	root, err := os.MkdirTemp("", "tos-compat-")
	if err != nil {
		return nil, err
	}
	if h.root, err = filepath.EvalSymlinks(root); err != nil {
		return nil, err
	}
	h.home = filepath.Join(h.root, "home")
	h.state = filepath.Join(h.home, ".local", "state")
	h.config = filepath.Join(h.home, ".config")
	h.data = filepath.Join(h.home, ".local", "share")
	h.cache = filepath.Join(h.home, ".cache")
	h.run = filepath.Join(h.root, "run")
	h.work = filepath.Join(h.root, "work")
	h.bin = filepath.Join(h.root, "bin")
	h.in = filepath.Join(h.root, "in.sock")
	h.out = filepath.Join(h.root, "out.sock")
	for _, d := range []string{h.state, h.config, h.data, h.cache, h.run, h.work, h.bin, filepath.Join(h.config, "opencode")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return h, err
		}
	}
	if err := os.WriteFile(filepath.Join(h.home, ".zshrc"), nil, 0o644); err != nil {
		return h, err
	}

	if err := h.buildPlugin(); err != nil {
		return h, fmt.Errorf("build plugin: %w", err)
	}
	if err := h.installOpencode(); err != nil {
		return h, err
	}
	if err := h.installTmux(); err != nil {
		return h, err
	}
	if h.svcPort, err = freePort(); err != nil {
		return h, err
	}
	if h.mockPort, err = freePort(); err != nil {
		return h, err
	}
	h.env = h.buildEnv()
	if h.mock, err = startMock(h.mockPort, filepath.Join(h.root, "mock.log")); err != nil {
		return h, fmt.Errorf("mock provider: %w", err)
	}
	if err := h.writeOpencodeConfig(); err != nil {
		return h, err
	}
	if err := h.startService(); err != nil {
		return h, err
	}
	return h, nil
}

func freePort() (int, error) {
	for range 20 {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return 0, err
		}
		p := l.Addr().(*net.TCPAddr).Port
		l.Close()
		if p != UserServicePort {
			return p, nil
		}
	}
	return 0, errors.New("no free port")
}

// buildPlugin builds the daemon from this checkout with the caller's Go environment, before any sandbox
// environment exists (a sandbox HOME would put a read-only module cache inside the sandbox).
func (h *H) buildPlugin() error {
	h.plugin = filepath.Join(h.root, "tmux-opencode-status")
	cmd := exec.Command("go", "build", "-o", h.plugin, "./cmd/tmux-opencode-status")
	cmd.Dir = h.cfg.RepoRoot
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%v: %s", err, out)
	}
	out, _ := exec.Command("git", "-C", h.cfg.RepoRoot, "rev-parse", "--short", "HEAD").Output()
	h.pluginCommit = strings.TrimSpace(string(out))
	if dirty, _ := exec.Command("git", "-C", h.cfg.RepoRoot, "status", "--porcelain").Output(); len(bytes.TrimSpace(dirty)) > 0 {
		h.pluginCommit += " (with uncommitted changes)"
	}
	v, _ := os.ReadFile(filepath.Join(h.cfg.RepoRoot, "VERSION"))
	h.pluginV = strings.TrimSpace(string(v))
	return nil
}

// installOpencode puts the requested OpenCode at a path unique to this sandbox (downloaded there, or a copy of
// TOS_OPENCODE_BIN), so cleanup can find its processes without touching the user's own. Nothing is kept outside
// the sandbox: every run downloads the release again.
func (h *H) installOpencode() error {
	h.opencode = filepath.Join(h.bin, "opencode")
	if src := h.cfg.OpencodeBin; src != "" {
		if out, err := exec.Command("cp", "-c", src, h.opencode).CombinedOutput(); err != nil {
			if out2, err2 := exec.Command("cp", src, h.opencode).CombinedOutput(); err2 != nil {
				return fmt.Errorf("copy %s: %v %s / %v %s", src, err, out, err2, out2)
			}
		}
	} else if err := fetchOpencode(h.cfg.OpencodeVersion, h.opencode); err != nil {
		return fmt.Errorf("download OpenCode %s: %w", h.cfg.OpencodeVersion, err)
	}
	out, err := exec.Command(h.opencode, "--version").Output()
	if err != nil {
		return fmt.Errorf("%s --version: %w", h.opencode, err)
	}
	h.ocVersion = strings.TrimPrefix(strings.TrimSpace(string(out)), "opencode v")
	h.ocVersion = strings.TrimPrefix(h.ocVersion, "v")
	if h.cfg.OpencodeBin == "" && h.ocVersion != h.cfg.OpencodeVersion {
		return fmt.Errorf("downloaded OpenCode reports %q, want %q", h.ocVersion, h.cfg.OpencodeVersion)
	}
	return nil
}

// fetchOpencode downloads the macOS release asset, verifies it against the digest GitHub records, and extracts
// the opencode binary to dst.
func fetchOpencode(version, dst string) error {
	arch := map[string]string{"arm64": "arm64", "amd64": "x64"}[runtime.GOARCH]
	if runtime.GOOS != "darwin" || arch == "" {
		return fmt.Errorf("unsupported platform %s/%s", runtime.GOOS, runtime.GOARCH)
	}
	asset := "opencode-darwin-" + arch + ".zip"
	digest, url, err := releaseAsset(version, asset)
	if err != nil {
		return err
	}
	resp, err := http.Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("GET %s: %s", url, resp.Status)
	}
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(raw)
	if got := "sha256:" + hex.EncodeToString(sum[:]); digest != "" && got != digest {
		return fmt.Errorf("%s checksum %s, release says %s", asset, got, digest)
	}
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return err
	}
	for _, f := range zr.File {
		if f.Name != "opencode" {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		defer rc.Close()
		w, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
		if err != nil {
			return err
		}
		if _, err := io.Copy(w, rc); err != nil {
			w.Close()
			return err
		}
		return w.Close()
	}
	return fmt.Errorf("%s has no opencode binary", asset)
}

// releaseAsset returns the sha256 digest GitHub records for a release asset and its download URL.
func releaseAsset(version, asset string) (digest, url string, err error) {
	api := "https://api.github.com/repos/anomalyco/opencode/releases/tags/v" + version
	req, _ := http.NewRequest("GET", api, nil)
	req.Header.Set("Accept", "application/vnd.github+json")
	if tok := os.Getenv("GITHUB_TOKEN"); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", "", fmt.Errorf("GET %s: %s", api, resp.Status)
	}
	var rel struct {
		Assets []struct {
			Name   string `json:"name"`
			Digest string `json:"digest"`
			URL    string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&rel); err != nil {
		return "", "", err
	}
	for _, a := range rel.Assets {
		if a.Name == asset {
			return a.Digest, a.URL, nil
		}
	}
	return "", "", fmt.Errorf("release v%s has no asset %s", version, asset)
}

func (h *H) installTmux() error {
	h.tmux = filepath.Join(h.bin, "tmux")
	if err := os.Symlink(h.cfg.TmuxBin, h.tmux); err != nil {
		return err
	}
	out, err := exec.Command(h.tmux, "-V").Output()
	if err != nil {
		return fmt.Errorf("tmux -V: %w", err)
	}
	h.tmuxVersion = strings.TrimSpace(string(out))
	return nil
}

// buildEnv is the environment of every sandbox process: HOME, XDG directories and the runtime directory point into
// the sandbox, the sandbox bin directory is first on PATH, and OpenCode does not update itself.
func (h *H) buildEnv() []string {
	drop := []string{"HOME=", "XDG_", "TMUX=", "TMUX_PANE=", "OPENCODE_", "HERDR_ENV=", "HC_TERMINAL_ID=", "ZDOTDIR=", "PATH=", "EDITOR=", "VISUAL="}
	var env []string
outer:
	for _, kv := range os.Environ() {
		for _, p := range drop {
			if strings.HasPrefix(kv, p) {
				continue outer
			}
		}
		env = append(env, kv)
	}
	return append(env,
		"HOME="+h.home,
		"ZDOTDIR="+h.home,
		"XDG_CONFIG_HOME="+h.config,
		"XDG_STATE_HOME="+h.state,
		"XDG_DATA_HOME="+h.data,
		"XDG_CACHE_HOME="+h.cache,
		"XDG_RUNTIME_DIR="+h.run,
		"PATH="+h.bin+":/usr/bin:/bin:/usr/sbin:/sbin",
		"OPENCODE_DISABLE_AUTOUPDATE=1",
		"MOCK_API_KEY=sk-mock",
	)
}

// sh runs a command in the sandbox environment.
func (h *H) sh(name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	cmd.Env = h.env
	cmd.Dir = h.work
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func (h *H) writeOpencodeConfig() error {
	cfg := map[string]any{
		"$schema": "https://opencode.ai/config.json",
		"model":   "mock/ok",
		"providers": map[string]any{
			"mock": map[string]any{
				"name":     "Mock",
				"env":      []string{"MOCK_API_KEY"},
				"package":  "@opencode/ai/providers/openai-compatible",
				"settings": map[string]any{"baseURL": fmt.Sprintf("http://127.0.0.1:%d/v1", h.mockPort)},
				"models":   map[string]any{"ok": map[string]any{"name": "OK"}},
			},
		},
	}
	b, _ := json.MarshalIndent(cfg, "", "  ")
	return os.WriteFile(filepath.Join(h.config, "opencode", "opencode.json"), b, 0o644)
}

// startService configures the sandbox service on its own loopback port and starts it.
func (h *H) startService() error {
	for _, args := range [][]string{
		{"service", "set", "port", strconv.Itoa(h.svcPort)},
		{"service", "set", "hostname", "127.0.0.1"},
		{"service", "set", "env", "MOCK_API_KEY", "sk-mock"},
		{"service", "set", "env", "OPENCODE_DISABLE_AUTOUPDATE", "1"},
		{"service", "start"},
	} {
		if out, err := h.sh(h.opencode, args...); err != nil {
			return fmt.Errorf("opencode %s: %v: %s", strings.Join(args, " "), err, out)
		}
	}
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if d, err := h.disc(); err == nil {
			if s, _, err := h.api("GET", "/api/info", nil); err == nil && s == 200 {
				_ = d
				return nil
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	return errors.New("the sandbox service did not become ready within 20 s")
}

// Discovery is the service discovery file.
type Discovery struct {
	ID, Password, URL, Version string
	PID                        int
}

// disc reads the sandbox discovery file and refuses anything that is not the sandbox service.
func (h *H) disc() (Discovery, error) {
	var d Discovery
	b, err := os.ReadFile(h.discoveryPath())
	if err != nil {
		return d, err
	}
	if err := json.Unmarshal(b, &d); err != nil {
		return d, err
	}
	if want := fmt.Sprintf("http://127.0.0.1:%d", h.svcPort); strings.TrimSuffix(d.URL, "/") != want {
		return d, fmt.Errorf("discovery URL %q is not the sandbox service %s", d.URL, want)
	}
	return d, nil
}

var httpc = &http.Client{Timeout: 30 * time.Second}

// apiAs sends a request with explicit credentials; auth=false sends none.
func (h *H) apiAs(method, path string, body any, auth bool, user, password string, header map[string]string) (int, []byte, error) {
	d, err := h.disc()
	if err != nil {
		return 0, nil, err
	}
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, strings.TrimSuffix(d.URL, "/")+path, rd)
	if err != nil {
		return 0, nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if auth {
		req.SetBasicAuth(user, password)
	}
	for k, v := range header {
		req.Header.Set(k, v)
	}
	resp, err := httpc.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	return resp.StatusCode, b, err
}

func (h *H) api(method, path string, body any) (int, []byte, error) {
	d, err := h.disc()
	if err != nil {
		return 0, nil, err
	}
	return h.apiAs(method, path, body, true, "opencode", d.Password, nil)
}

// stopProcesses ends everything the sandbox started: tmux servers (and the TUIs in them), the daemon, the service,
// the mock, and any remaining process running the sandbox opencode binary.
func (h *H) stopProcesses() {
	if h.plugin != "" {
		for _, sock := range []string{h.in} {
			cmd := exec.Command(h.plugin, "stop", "-S", sock)
			cmd.Env = h.env
			_ = cmd.Run()
		}
	}
	for _, sock := range []string{h.in, h.out} {
		if h.cfg.TmuxBin != "" {
			_ = exec.Command(h.cfg.TmuxBin, "-S", sock, "kill-server").Run()
		}
	}
	if h.opencode != "" {
		_, _ = h.sh(h.opencode, "service", "stop")
		if d, err := h.disc(); err == nil && d.PID > 0 {
			_ = syscall.Kill(d.PID, syscall.SIGKILL)
		}
		time.Sleep(300 * time.Millisecond)
		for _, pid := range h.sandboxPIDs() {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	}
	if h.mock != nil {
		h.mock.Close()
	}
}

// sandboxPIDs lists processes whose executable is the sandbox opencode binary.
func (h *H) sandboxPIDs() []int {
	out, _ := exec.Command("lsof", "-c", "opencode", "-a", "-d", "txt", "-Fpn").Output()
	var pids []int
	pid := 0
	for _, l := range strings.Split(string(out), "\n") {
		switch {
		case strings.HasPrefix(l, "p"):
			pid, _ = strconv.Atoi(l[1:])
		case strings.HasPrefix(l, "n") && l[1:] == h.opencode && pid > 0:
			pids = append(pids, pid)
		}
	}
	return pids
}

func (h *H) cleanup() {
	h.stopProcesses()
	if h.cfg.Keep || h.root == "" {
		return
	}
	_ = filepath.Walk(h.root, func(p string, info os.FileInfo, err error) error {
		if err == nil && info.IsDir() {
			_ = os.Chmod(p, 0o755)
		}
		return nil
	})
	_ = os.RemoveAll(h.root)
}
