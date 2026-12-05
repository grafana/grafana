package main

import (
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	mainName = "main"
	// One local process answers for the frontend CDN, by the worktree's host name (`grafana-<name>.localhost`).
	servePort = 3399
	// Every host name carries the grafana- prefix so it cannot clash with another project's .localhost names.
	hostPrefix  = "grafana-"
	traefikHost = hostPrefix + "traefik.localhost"
)

// reservedNames are worktree names whose host name the setup itself uses.
var reservedNames = []string{"traefik"}

// hostFor is the host name a worktree is served on.
func hostFor(name string) string { return hostPrefix + name + ".localhost" }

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

// nameFromHost returns the `<name>` of a `grafana-<name>.localhost[:port]` host. It is the worktree the proxy routed the
// request for, and the same rule the backend applies to pick a frontend.
func nameFromHost(host string) (string, bool) {
	if withoutPort, _, err := net.SplitHostPort(host); err == nil {
		host = withoutPort
	}
	label, ok := strings.CutSuffix(host, ".localhost")
	if !ok {
		return "", false
	}
	name, ok := strings.CutPrefix(label, hostPrefix)
	return name, ok && frontendName.MatchString(name)
}

// entry is one worktree of this repository.
type entry struct{ Name, Path string }

// homeDir holds the Traefik configuration, the server's pid file and its log.
func homeDir() string {
	if dir := os.Getenv("GRAFANA_WORKTREES_HOME"); dir != "" {
		return dir
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".grafana-worktrees")
}

func routesDir() string { return filepath.Join(homeDir(), "traefik", "dynamic") }

// parseWorktrees reads `git worktree list --porcelain`. A worktree is named after its directory, and one whose
// directory is gone, or whose name cannot be a host name, is skipped.
func parseWorktrees(porcelain string) []entry {
	var entries []entry
	for _, block := range strings.Split(porcelain, "\n\n") {
		path, ok := "", false
		for _, line := range strings.Split(block, "\n") {
			if rest, found := strings.CutPrefix(line, "worktree "); found {
				path, ok = rest, true
			}
			if line == "prunable" || strings.HasPrefix(line, "prunable ") {
				ok = false
				break
			}
		}
		if !ok {
			continue
		}
		if name, valid := sanitizeName(deriveName(path)); valid && !slices.ContainsFunc(entries, func(e entry) bool { return e.Name == name }) {
			entries = append(entries, entry{Name: name, Path: path})
		}
	}
	return entries
}

var worktreeCache struct {
	sync.Mutex
	at      time.Time
	entries []entry
}

// listWorktrees is a variable so tests can supply worktrees without a git repository.
var listWorktrees = func() []entry {
	worktreeCache.Lock()
	defer worktreeCache.Unlock()
	if time.Since(worktreeCache.at) > 2*time.Second {
		out, _ := git(".", "worktree", "list", "--porcelain")
		worktreeCache.entries, worktreeCache.at = parseWorktrees(out), time.Now()
	}
	return worktreeCache.entries
}

func findWorktree(name string) (entry, bool) {
	for _, e := range listWorktrees() {
		if e.Name == name {
			return e, true
		}
	}
	return entry{}, false
}

// isBuilt says whether a worktree has a build the CDN can serve.
func isBuilt(e entry) bool {
	_, err := os.Stat(filepath.Join(e.Path, manifestFile))
	return err == nil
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
	return name, name != "" && !slices.Contains(reservedNames, name)
}

// deriveName names a worktree after its directory: `grafana` is "main" and a `grafana-` prefix is dropped.
func deriveName(root string) string {
	dir := filepath.Base(root)
	if dir == "grafana" {
		return mainName
	}
	return strings.TrimPrefix(dir, "grafana-")
}
