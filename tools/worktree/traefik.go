package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"go.yaml.in/yaml/v3"
)

const (
	backendService   = mainName + "-be"
	cdnService       = "frontend-cdn"
	dashboardService = "worktrees-dashboard"
	// worktreeHost matches every `grafana-<name>.localhost`, so one set of routes covers all worktrees.
	worktreeHost = "HostRegexp(`^" + hostPrefix + "[a-z0-9-]+\\.localhost$`)"
)

// backendPublicPaths are the /public paths the backend serves (plugin bundles and API docs), unlike the frontend's
// own build output.
var backendPublicPaths = []string{"/public/plugins", "/public/openapi3", "/public/api-merged"}

// hostAddress is how Traefik reaches processes on this machine. Docker Desktop maps host.docker.internal to the
// host's loopback. On Linux it points at the bridge, which loopback-only services are not reachable on, so Traefik
// runs on the host network there instead (see docker-compose.linux.yaml).
func hostAddress(goos string) string {
	if goos == "linux" {
		return "127.0.0.1"
	}
	return "host.docker.internal"
}

func upstream(goos string, port int) map[string]any {
	url := fmt.Sprintf("http://%s:%d", hostAddress(goos), port)
	return map[string]any{"loadBalancer": map[string]any{"servers": []any{map[string]any{"url": url}}}}
}

// routes is the whole Traefik configuration, the same for every worktree. Traefik forwards the Host header
// unchanged, so the CDN and the backend each pick the worktree from `grafana-<name>.localhost` themselves. A worktree's
// built assets (/public) go to the frontend CDN and everything else to the shared backend.
func routes(goos string) ([]byte, error) {
	backendPaths := make([]string, 0, len(backendPublicPaths))
	for _, p := range backendPublicPaths {
		backendPaths = append(backendPaths, fmt.Sprintf("PathPrefix(`%s`)", p))
	}
	router := func(rule, service string, priority int) map[string]any {
		return map[string]any{"rule": rule, "service": service, "priority": priority, "entryPoints": []string{"web"}}
	}
	config := map[string]any{"http": map[string]any{
		"routers": map[string]any{
			// Above the worktree routes, which also match these host names.
			"traefik-dashboard": router(fmt.Sprintf("Host(`%s`)", traefikHost), "api@internal", 1000),
			dashboardService:    router(fmt.Sprintf("Host(`%s`)", dashboardHost), dashboardService, 1000),
			"wt-backend-assets": router(worktreeHost+" && ("+strings.Join(backendPaths, " || ")+")", backendService, 200),
			"wt-assets":         router(worktreeHost+" && PathPrefix(`/public`)", cdnService, 100),
			"wt-app":            router(worktreeHost, backendService, 1),
		},
		"services": map[string]any{
			backendService:   upstream(goos, backendPort()),
			cdnService:       upstream(goos, servePort),
			dashboardService: upstream(goos, servePort),
		},
	}}
	return yaml.Marshal(config)
}

func composeFile(root, goos string) string {
	name := "docker-compose.yaml"
	if goos == "linux" {
		name = "docker-compose.linux.yaml"
	}
	return filepath.Join(root, "devenv", "worktrees", name)
}

// routesFile is the one Traefik file; older versions also wrote one per worktree next to it.
const routesFile = "_traefik.yml"

// writeRoutes writes the Traefik configuration and removes the per-worktree files older versions left behind, which
// would shadow the shared routes. An unchanged file is left alone so Traefik does not reload on every run.
func writeRoutes() error {
	if err := os.MkdirAll(registryDir(), 0o750); err != nil {
		return err
	}
	// #nosec G301 -- the Traefik container reads this folder through a bind mount.
	if err := os.MkdirAll(routesDir(), 0o755); err != nil {
		return err
	}
	old, _ := filepath.Glob(filepath.Join(routesDir(), "*.yml"))
	for _, file := range old {
		if filepath.Base(file) != routesFile {
			_ = os.Remove(file)
		}
	}
	data, err := routes(runtime.GOOS)
	if err != nil {
		return err
	}
	path := filepath.Join(routesDir(), routesFile)
	// #nosec G304 -- a fixed file name inside the Traefik folder.
	if current, err := os.ReadFile(path); err == nil && string(current) == string(data) {
		return nil
	}
	return os.WriteFile(path, data, 0o644)
}

func compose(root string, args ...string) error {
	// #nosec G204 -- docker, with a compose file this tool picks and arguments it builds itself.
	cmd := exec.Command("docker", append([]string{"compose", "-f", composeFile(root, runtime.GOOS)}, args...)...)
	cmd.Env = append(os.Environ(), "GRAFANA_WORKTREES_HOME="+homeDir())
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
}

func traefikUp(root string) error {
	if err := writeRoutes(); err != nil {
		return err
	}
	return compose(root, "up", "-d")
}
