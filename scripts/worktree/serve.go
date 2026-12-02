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

// staticFiles are the dashboard's own files, by URL path.
var staticFiles = map[string]string{
	"/":              "dashboard/index.html",
	"/dashboard.css": "dashboard/dashboard.css",
	"/dashboard.js":  "dashboard/dashboard.js",
}

func pidFile() string { return filepath.Join(homeDir(), "serve.pid") }
func logFile() string { return filepath.Join(homeDir(), "serve.log") }

// mainCheckout is where the backend runs: the parent of the repository's common git directory.
type mainCheckout struct{ Path, Branch string }

func findMainCheckout(root string) mainCheckout {
	out, err := exec.Command("git", "-C", root, "rev-parse", "--path-format=absolute", "--git-common-dir").Output()
	if err != nil {
		return mainCheckout{}
	}
	path := filepath.Dir(strings.TrimSpace(string(out)))
	branch, _ := exec.Command("git", "-C", path, "branch", "--show-current").Output()
	return mainCheckout{Path: path, Branch: strings.TrimSpace(string(branch))}
}

// commitsAheadOfMain lists the subjects of the branch's commits that are not on origin/main yet.
func commitsAheadOfMain(worktreePath string) []string {
	out, err := exec.Command("git", "-C", worktreePath, "log", "origin/main..HEAD", "--format=%s", "-n", "5").Output()
	if err != nil {
		return []string{}
	}
	lines := []string{}
	for _, line := range strings.Split(string(out), "\n") {
		if line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

type backendInfo struct {
	Name   string  `json:"name"`
	Port   int     `json:"port"`
	Up     bool    `json:"up"`
	Path   *string `json:"path"`
	Branch *string `json:"branch"`
}

type worktreeInfo struct {
	Name        string   `json:"name"`
	Branch      string   `json:"branch"`
	Built       bool     `json:"built"`
	BuiltAt     *int64   `json:"builtAt"`
	Description *string  `json:"description"`
	Commits     []string `json:"commits"`
}

type dashboardData struct {
	Backend   backendInfo    `json:"backend"`
	Worktrees []worktreeInfo `json:"worktrees"`
}

func nonEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func (s *server) data() dashboardData {
	backend := backendInfo{
		Name: mainName, Port: backendPort(), Up: listening(backendPort()),
		Path: nonEmpty(s.main.Path), Branch: nonEmpty(s.main.Branch),
	}
	worktrees := []worktreeInfo{}
	for _, e := range readRegistry() {
		state := buildStateOf(e)
		info := worktreeInfo{
			Name: e.Name, Branch: e.Branch, Built: state.Built, Description: nonEmpty(e.Description),
			Commits: commitsAheadOfMain(e.Path),
		}
		if state.Built {
			ms := state.BuiltAt.UnixMilli()
			info.BuiltAt = &ms
		}
		worktrees = append(worktrees, info)
	}
	return dashboardData{Backend: backend, Worktrees: worktrees}
}

type server struct{ main mainCheckout }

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

	switch {
	case r.URL.Path == "/api/worktrees":
		h.Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(s.data())
	case strings.HasPrefix(r.URL.Path, "/fonts/inter/"):
		s.serveFont(w, r, strings.TrimPrefix(r.URL.Path, "/fonts/inter/"))
	default:
		file, ok := staticFiles[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		data, err := fs.ReadFile(dashboardFiles, file)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		h.Set("Content-Type", mimeFor(file))
		_, _ = w.Write(data)
	}
}

func mimeFor(file string) string {
	switch filepath.Ext(file) {
	case ".css":
		return "text/css; charset=utf-8"
	case ".js":
		return "text/javascript; charset=utf-8"
	}
	return "text/html; charset=utf-8"
}

// serveFont serves Grafana's own Inter font from the main checkout, so the dashboard matches the app.
func (s *server) serveFont(w http.ResponseWriter, r *http.Request, name string) {
	if s.main.Path == "" {
		http.NotFound(w, r)
		return
	}
	root, err := os.OpenRoot(filepath.Join(s.main.Path, "public", "fonts", "inter"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer root.Close()
	file, err := root.Open(name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || info.IsDir() {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "max-age=3600")
	http.ServeContent(w, r, info.Name(), info.ModTime(), file)
}

// serve runs the dashboard and the frontend CDN in the foreground.
func serve(root string, background bool) error {
	if !background {
		if err := traefikUp(root); err != nil {
			return err
		}
	}
	listener, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(servePort)))
	if err != nil {
		if errors.Is(err, syscall.EADDRINUSE) {
			return fmt.Errorf("port %d is in use; the worktree server is probably already running (`mise run worktree:traefik:down` stops it)", servePort)
		}
		return err
	}
	if err := os.MkdirAll(homeDir(), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(pidFile(), []byte(strconv.Itoa(os.Getpid())), 0o644); err != nil {
		return err
	}
	defer os.Remove(pidFile())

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
	if err := os.MkdirAll(homeDir(), 0o755); err != nil {
		return err
	}
	log, err := os.OpenFile(logFile(), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer log.Close()
	self, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(self, "serve", "--background")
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
