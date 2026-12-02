package main

import (
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	mainName = "main"
	// One local process answers for both the dashboard (by its own host name) and the frontend CDN (by
	// the X-Grafana-Frontend header).
	servePort     = 3399
	dashboardHost = "worktrees.localhost"
	// Set per worktree by the proxy. Must match webassets.FrontendHeader.
	frontendHeader = "X-Grafana-Frontend"
)

// backendPort is where the shared backend listens: 3000, like a plain `make run`, unless
// GRAFANA_WORKTREES_BACKEND_PORT says another process already holds it.
func backendPort() int {
	if port, err := strconv.Atoi(os.Getenv("GRAFANA_WORKTREES_BACKEND_PORT")); err == nil && port > 0 {
		return port
	}
	return 3000
}

// manifestFile is relative to a worktree root; the backend reads it to find the bundles.
var manifestFile = filepath.Join("public", "build", "assets-manifest.json")

// frontendName is a single DNS label, the same shape the backend accepts.
var frontendName = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)

// entry is one registered worktree.
type entry struct {
	Name        string `json:"name"`
	Path        string `json:"path"`
	Branch      string `json:"branch"`
	Description string `json:"description,omitempty"`
}

// homeDir holds the registry and the Traefik route files.
func homeDir() string {
	if dir := os.Getenv("GRAFANA_WORKTREES_HOME"); dir != "" {
		return dir
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".grafana-worktrees")
}

func registryDir() string { return filepath.Join(homeDir(), "registry") }
func routesDir() string   { return filepath.Join(homeDir(), "traefik", "dynamic") }

// readRegistry returns the registered worktrees by name. Unreadable entries are skipped.
func readRegistry() []entry {
	files, _ := filepath.Glob(filepath.Join(registryDir(), "*.json"))
	var entries []entry
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		var e entry
		if json.Unmarshal(data, &e) != nil || e.Name == "" {
			continue
		}
		entries = append(entries, e)
	}
	slices.SortFunc(entries, func(a, b entry) int { return strings.Compare(a.Name, b.Name) })
	return entries
}

func findEntry(name string) (entry, bool) {
	for _, e := range readRegistry() {
		if e.Name == name {
			return e, true
		}
	}
	return entry{}, false
}

func writeEntry(e entry) error {
	data, err := json.MarshalIndent(e, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(registryDir(), e.Name+".json"), append(data, '\n'), 0o644)
}

func removeRegistration(name string) {
	_ = os.Remove(filepath.Join(registryDir(), name+".json"))
	_ = os.Remove(filepath.Join(routesDir(), name+".yml"))
}

// buildState says whether a worktree has a build the CDN can serve, and when it was written.
type buildState struct {
	Built   bool
	BuiltAt time.Time
}

func buildStateOf(e entry) buildState {
	info, err := os.Stat(filepath.Join(e.Path, manifestFile))
	if err != nil {
		return buildState{}
	}
	return buildState{Built: true, BuiltAt: info.ModTime()}
}

func listening(port int) bool {
	conn, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), 300*time.Millisecond)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

var (
	nonNameChars = regexp.MustCompile(`[^a-z0-9-]+`)
	hyphenRuns   = regexp.MustCompile(`-+`)
)

// sanitizeName turns a directory name into a DNS label.
func sanitizeName(raw string) (string, bool) {
	name := nonNameChars.ReplaceAllString(strings.ToLower(raw), "-")
	name = strings.Trim(hyphenRuns.ReplaceAllString(name, "-"), "-")
	if len(name) > 40 {
		name = strings.TrimRight(name[:40], "-")
	}
	return name, name != ""
}

// deriveName names a worktree after its directory: `grafana` is "main" and a `grafana-` prefix is dropped.
func deriveName(root string) string {
	dir := filepath.Base(root)
	if dir == "grafana" {
		return mainName
	}
	return strings.TrimPrefix(dir, "grafana-")
}
