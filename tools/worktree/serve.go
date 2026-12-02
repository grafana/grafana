package main

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

//go:embed dashboard
var dashboardFiles embed.FS

var dashboardHosts = map[string]bool{
	dashboardHost:                          true,
	fmt.Sprintf("127.0.0.1:%d", servePort): true,
	fmt.Sprintf("localhost:%d", servePort): true,
}

func pidFile() string { return filepath.Join(homeDir(), "serve.pid") }
func logFile() string { return filepath.Join(homeDir(), "serve.log") }

// mainCheckout is where the backend runs: the parent of the repository's common git directory.
type mainCheckout struct{ Path, Branch string }

func findMainCheckout(root string) mainCheckout {
	gitDir, err := git(root, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return mainCheckout{}
	}
	path := filepath.Dir(gitDir)
	return mainCheckout{Path: path, Branch: branchOf(path)}
}

// commitsAheadOfMain lists the subjects of the branch's commits that are not on origin/main yet.
func commitsAheadOfMain(worktreePath string) []string {
	out, _ := git(worktreePath, "log", "origin/main..HEAD", "--format=%s", "-n", "5")
	commits := []string{}
	for _, line := range strings.Split(out, "\n") {
		if line != "" {
			commits = append(commits, line)
		}
	}
	return commits
}

type backendInfo struct {
	Name   string `json:"name"`
	Port   int    `json:"port"`
	Up     bool   `json:"up"`
	Path   string `json:"path"`
	Branch string `json:"branch"`
}

type worktreeInfo struct {
	Name        string   `json:"name"`
	URL         string   `json:"url"`
	Branch      string   `json:"branch"`
	Built       bool     `json:"built"`
	BuiltAtMs   int64    `json:"builtAt"`
	Description string   `json:"description"`
	Commits     []string `json:"commits"`
}

type dashboardData struct {
	Backend   backendInfo    `json:"backend"`
	Worktrees []worktreeInfo `json:"worktrees"`
}

type server struct{ main mainCheckout }

func (s *server) data() dashboardData {
	backend := backendInfo{
		Name: mainName, Port: backendPort(), Up: listening(backendPort()), Path: s.main.Path, Branch: s.main.Branch,
	}
	entries := readRegistry()
	worktrees := make([]worktreeInfo, 0, len(entries))
	for _, e := range entries {
		state := buildStateOf(e)
		info := worktreeInfo{
			Name: e.Name, URL: "http://" + hostFor(e.Name), Branch: branchOf(e.Path), Built: state.Built, Description: e.Description,
			Commits: commitsAheadOfMain(e.Path),
		}
		if state.Built {
			info.BuiltAtMs = state.BuiltAt.UnixMilli()
		}
		worktrees = append(worktrees, info)
	}
	return dashboardData{Backend: backend, Worktrees: worktrees}
}

// ServeHTTP answers the dashboard's own host names with the dashboard and everything else, a worktree's origin
// reached through the proxy, with the frontend CDN. The dashboard's names are matched exactly so a rebinding page
// cannot read the worktree paths it lists.
func (s *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if dashboardHosts[r.Host] {
		s.serveDashboard(w, r)
		return
	}
	serveCDN(w, r)
}

func (s *server) serveDashboard(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'self'")
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	switch rel, isFont := strings.CutPrefix(r.URL.Path, "/fonts/inter/"); {
	case r.URL.Path == "/api/worktrees":
		h.Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(s.data())
	case isFont:
		// Grafana's own font, so the dashboard matches the app.
		fonts := filepath.Join(s.main.Path, "public", "fonts", "inter")
		if s.main.Path == "" || !serveFromRoot(w, r, fonts, rel, "max-age=3600") {
			http.NotFound(w, r)
		}
	default:
		files, _ := fs.Sub(dashboardFiles, "dashboard")
		http.FileServerFS(files).ServeHTTP(w, r)
	}
}

// serve runs the dashboard and the frontend CDN in the foreground.
func serve(root string) error {
	listener, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(servePort)))
	if err != nil {
		if errors.Is(err, syscall.EADDRINUSE) {
			return fmt.Errorf("port %d is in use; the worktree server is probably already running (`mise run worktree:traefik:down` stops it)", servePort)
		}
		return err
	}
	if err := os.MkdirAll(homeDir(), 0o750); err != nil {
		return err
	}
	if err := os.WriteFile(pidFile(), []byte(strconv.Itoa(os.Getpid())), 0o644); err != nil {
		return err
	}
	defer func() { _ = os.Remove(pidFile()) }()
	// Already running when another command started this server, so this only matters for `worktree:serve` by hand.
	if err := traefikUp(root); err != nil {
		return err
	}

	srv := &http.Server{Handler: &server{main: findMainCheckout(root)}, ReadHeaderTimeout: 10 * time.Second}
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-stop
		_ = srv.Close()
	}()

	fmt.Printf("Worktree dashboard: http://%s\n", dashboardHost)
	fmt.Printf("Frontend CDN: serving each registered worktree's public/ folder on 127.0.0.1:%d\n", servePort)
	if err := srv.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// ensureServe starts the worktree server in the background unless it is already listening.
func ensureServe(root string) error {
	if listening(servePort) {
		return nil
	}
	if err := os.MkdirAll(homeDir(), 0o750); err != nil {
		return err
	}
	log, err := os.OpenFile(logFile(), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = log.Close() }()
	self, err := os.Executable()
	if err != nil {
		return err
	}
	// #nosec G204 -- self is this program's own path.
	cmd := exec.Command(self, "serve")
	cmd.Dir = root
	cmd.Stdout, cmd.Stderr = log, log
	detach(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	_ = cmd.Process.Release()
	for range 50 {
		if listening(servePort) {
			fmt.Printf("Started the worktree server in the background (log: %s).\n", logFile())
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return fmt.Errorf("the worktree server did not start; see %s", logFile())
}

func serveStop() {
	data, err := os.ReadFile(pidFile())
	pid, convErr := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || convErr != nil {
		fmt.Println("The worktree server is not running.")
		return
	}
	if proc, err := os.FindProcess(pid); err == nil && proc.Signal(syscall.SIGTERM) == nil {
		fmt.Printf("Stopped the worktree server (pid %d).\n", pid)
		return
	}
	fmt.Println("The worktree server is not running.")
	_ = os.Remove(pidFile())
}
