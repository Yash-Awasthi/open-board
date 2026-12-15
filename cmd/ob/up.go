package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/Yash-Awasthi/open-board/pkg/agents"
)

// upState records what `ob up` started so `ob down` stops exactly that.
type upState struct {
	Dir        string `json:"dir"`
	Port       int    `json:"port"`
	PublicPort int    `json:"public_port"`
	ServePID   int    `json:"serve_pid,omitempty"`
	TunnelPID  int    `json:"tunnel_pid,omitempty"`
	Tunnel     string `json:"tunnel,omitempty"`
	PublicURL  string `json:"public_url,omitempty"`
}

func upStatePath(dir string) string { return filepath.Join(dir, "up.json") }

func readUpState(dir string) upState {
	var s upState
	if data, err := os.ReadFile(upStatePath(dir)); err == nil {
		_ = json.Unmarshal(data, &s)
	}
	return s
}

func writeUpState(dir string, s upState) error {
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(upStatePath(dir), append(data, '\n'), 0o644)
}

func healthy(port int) bool {
	c := &http.Client{Timeout: 700 * time.Millisecond}
	resp, err := c.Get(fmt.Sprintf("http://127.0.0.1:%d/api/health", port))
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

// startDetached launches a background process with output in logPath.
func startDetached(exe string, args []string, logPath string) (int, error) {
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return 0, err
	}
	defer logFile.Close()
	fmt.Fprintf(logFile, "\n--- %s start %s %s ---\n", time.Now().Format(time.RFC3339), filepath.Base(exe), strings.Join(args, " "))
	run := func(breakaway bool) (*exec.Cmd, error) {
		cmd := exec.Command(exe, args...)
		cmd.Stdout, cmd.Stderr = logFile, logFile
		detach(cmd, breakaway)
		return cmd, cmd.Start()
	}
	cmd, err := run(true)
	if err != nil && runtime.GOOS == "windows" {
		// Some job objects forbid breakaway; a plain detached start still works there.
		cmd, err = run(false)
	}
	if err != nil {
		return 0, err
	}
	pid := cmd.Process.Pid
	_ = cmd.Process.Release()
	return pid, nil
}

func findCloudflared() (string, error) {
	if p, err := exec.LookPath("cloudflared"); err == nil {
		return p, nil
	}
	for _, p := range []string{
		filepath.Join(os.Getenv("ProgramFiles(x86)"), "cloudflared", "cloudflared.exe"),
		filepath.Join(os.Getenv("ProgramFiles"), "cloudflared", "cloudflared.exe"),
	} {
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	return "", errors.New("cloudflared not found; install it (winget install Cloudflare.cloudflared) or use --tunnel none")
}

var quickURL = regexp.MustCompile(`https://[a-z0-9-]+\.trycloudflare\.com`)

func cmdUp(g global, args []string) int {
	fs := newFlags("up")
	port := fs.Int("port", 4100, "local broker port")
	publicPort := fs.Int("public-port", 4101, "port serving only /mcp, token required")
	dir := fs.String("dir", ".board", "board directory")
	tunnel := fs.String("tunnel", envOr("OB_TUNNEL", "none"), "none, quick (random trycloudflare.com URL), named (cloudflare) or ngrok (env OB_TUNNEL)")
	name := fs.String("tunnel-name", "open-board", "named tunnel to run")
	hostname := fs.String("hostname", os.Getenv("OB_TUNNEL_HOST"), "fixed public hostname for named or ngrok (env OB_TUNNEL_HOST)")
	publicApprove := fs.Bool("public-approve", os.Getenv("OB_MCP_PUBLIC_APPROVE") == "1", "public /mcp: every write needs a single-use confirm token (env OB_MCP_PUBLIC_APPROVE=1)")
	publicReadOnly := fs.Bool("public-read-only", os.Getenv("OB_MCP_PUBLIC_READ_ONLY") == "1", "public /mcp: refuse every write (env OB_MCP_PUBLIC_READ_ONLY=1)")
	pos, ok := parse(fs, args)
	if !ok {
		return 2
	}
	if len(pos) > 0 {
		return misuse("up takes no positional arguments")
	}
	switch *tunnel {
	case "none", "quick":
	case "named", "ngrok":
		if *hostname == "" {
			return misuse("--tunnel " + *tunnel + " needs --hostname, the fixed public domain")
		}
	default:
		return misuse("--tunnel is none, quick, named or ngrok")
	}
	abs, err := filepath.Abs(*dir)
	if err != nil {
		return fail(err)
	}
	if err := os.MkdirAll(abs, 0o755); err != nil {
		return fail(err)
	}
	state := readUpState(abs)
	state.Dir, state.Port, state.PublicPort = abs, *port, *publicPort

	if healthy(*port) {
		fmt.Printf("broker   already running on 127.0.0.1:%d\n", *port)
	} else {
		exe, err := os.Executable()
		if err != nil {
			return fail(err)
		}
		serveArgs := []string{"serve", "--port", fmt.Sprint(*port), "--dir", abs,
			"--channel", g.channel, "--mcp-public-port", fmt.Sprint(*publicPort),
			fmt.Sprintf("--mcp-public-approve=%t", *publicApprove),
			fmt.Sprintf("--mcp-public-read-only=%t", *publicReadOnly)}
		pid, err := startDetached(exe, serveArgs, filepath.Join(abs, "serve.log"))
		if err != nil {
			return fail(fmt.Errorf("start broker: %w", err))
		}
		deadline := time.Now().Add(10 * time.Second)
		for !healthy(*port) {
			if time.Now().After(deadline) {
				return fail(fmt.Errorf("broker did not answer on port %d; see %s", *port, filepath.Join(abs, "serve.log")))
			}
			time.Sleep(150 * time.Millisecond)
		}
		state.ServePID = pid
		// Saved at once so `ob down` can stop it even if this command is killed later.
		_ = writeUpState(abs, state)
		fmt.Printf("broker   started (pid %d) on 127.0.0.1:%d\n", pid, *port)
	}

	if *tunnel != "none" {
		if state.TunnelPID > 0 && agents.Alive(state.TunnelPID) && state.Tunnel == *tunnel && state.PublicURL != "" {
			fmt.Printf("tunnel   already running (pid %d)\n", state.TunnelPID)
		} else {
			err := startTunnel(&state, *tunnel, *name, *hostname)
			_ = writeUpState(abs, state)
			if err != nil {
				return fail(err)
			}
			fmt.Printf("tunnel   started (pid %d)\n", state.TunnelPID)
		}
		// A token from the environment stays there: nothing secret is written to disk.
		if os.Getenv("OB_MCP_TOKEN") != "" {
			fmt.Printf("public   %s/mcp/<OB_MCP_TOKEN>/chatgpt (connector URL; token from the environment)\n", state.PublicURL)
		} else {
			token, err := publicToken(abs, "")
			if err != nil {
				return fail(err)
			}
			urlFile := filepath.Join(abs, "connector-url.txt")
			connector := state.PublicURL + "/mcp/" + token + "/chatgpt"
			if err := os.WriteFile(urlFile, []byte(connector+"\n"), 0o600); err != nil {
				return fail(err)
			}
			fmt.Printf("public   %s/mcp (connector URL with token in %s)\n", state.PublicURL, urlFile)
		}
	}
	if err := writeUpState(abs, state); err != nil {
		return fail(err)
	}
	fmt.Printf("chat     http://127.0.0.1:%d/chat\n", *port)
	fmt.Printf("board    http://127.0.0.1:%d/dashboard\n", *port)
	fmt.Printf("mcp      http://127.0.0.1:%d/mcp\n", *port)
	return 0
}

func startTunnel(state *upState, kind, name, hostname string) error {
	logPath := filepath.Join(state.Dir, "tunnel.log")
	origin := fmt.Sprintf("http://127.0.0.1:%d", state.PublicPort)
	host := strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(hostname, "https://"), "http://"), "/")
	if kind == "ngrok" {
		exe, err := exec.LookPath("ngrok")
		if err != nil {
			return errors.New("ngrok not found on PATH; install it and run: ngrok config add-authtoken <token>")
		}
		args := []string{"http", origin, "--url", "https://" + host, "--log", logPath, "--log-format", "logfmt"}
		pid, err := startDetached(exe, args, filepath.Join(state.Dir, "tunnel.out"))
		if err != nil {
			return fmt.Errorf("start ngrok: %w", err)
		}
		state.TunnelPID, state.Tunnel, state.PublicURL = pid, kind, "https://"+host
		// ngrok exits at once on a bad token or a domain it does not own.
		time.Sleep(3 * time.Second)
		if !agents.Alive(pid) {
			state.TunnelPID, state.PublicURL = 0, ""
			return fmt.Errorf("ngrok stopped right away; see %s and %s", logPath, filepath.Join(state.Dir, "tunnel.out"))
		}
		return nil
	}
	exe, err := findCloudflared()
	if err != nil {
		return err
	}
	var args []string
	if kind == "quick" {
		// A fresh log so the URL found below is this run's, not an old one.
		_ = os.Remove(logPath)
		args = []string{"tunnel", "--no-autoupdate", "--url", origin, "--logfile", logPath}
	} else {
		args = []string{"tunnel", "--no-autoupdate", "--logfile", logPath, "run", "--url", origin, name}
	}
	pid, err := startDetached(exe, args, filepath.Join(state.Dir, "tunnel.out"))
	if err != nil {
		return fmt.Errorf("start cloudflared: %w", err)
	}
	state.TunnelPID, state.Tunnel, state.PublicURL = pid, kind, ""
	if kind == "named" {
		state.PublicURL = "https://" + host
		return nil
	}
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if data, err := os.ReadFile(logPath); err == nil {
			if m := quickURL.Find(data); m != nil {
				state.PublicURL = string(m)
				return nil
			}
		}
		if !agents.Alive(pid) {
			break
		}
		time.Sleep(300 * time.Millisecond)
	}
	return fmt.Errorf("cloudflared gave no public URL; see %s", logPath)
}

func cmdDown(g global, args []string) int {
	fs := newFlags("down")
	dir := fs.String("dir", ".board", "board directory")
	if _, ok := parse(fs, args); !ok {
		return 2
	}
	abs, err := filepath.Abs(*dir)
	if err != nil {
		return fail(err)
	}
	state := readUpState(abs)
	stopped := 0
	for _, p := range []struct {
		what string
		pid  int
	}{{"tunnel", state.TunnelPID}, {"broker", state.ServePID}} {
		if p.pid <= 0 || !agents.Alive(p.pid) {
			continue
		}
		if err := agents.TerminatePID(p.pid); err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", p.what, err)
			continue
		}
		fmt.Printf("%-8s stopped (pid %d)\n", p.what, p.pid)
		stopped++
	}
	state.ServePID, state.TunnelPID, state.PublicURL = 0, 0, ""
	_ = writeUpState(abs, state)
	if stopped == 0 {
		fmt.Println("nothing started by ob up is running")
		if state.Port > 0 && healthy(state.Port) {
			fmt.Printf("a broker still answers on port %d; it was started some other way\n", state.Port)
		}
	}
	return 0
}
