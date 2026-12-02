// Command worktree runs several frontend branches against one shared backend, behind one shared Traefik. It is driven
// by `mise run worktree:*`; see devenv/worktrees/README.md.
//
// The backend always runs from the main checkout (`backend`). Every worktree builds its own frontend into its own
// `public/build` (`frontend` watches, `build` builds once; any other build works too), and the worktree server
// (`serve`) serves each worktree's `public/` folder under its own `<name>.localhost` origin. State lives in
// ~/.grafana-worktrees: a registry entry and a Traefik route file per worktree.
package main

import (
	"errors"
	"flag"
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

type options struct {
	name, description string
	fast              bool
}

// exitCode is returned by commands that run another program, so its exit code becomes ours.
type exitCode int

func (e exitCode) Error() string { return fmt.Sprintf("exit status %d", int(e)) }

func main() {
	if len(os.Args) < 2 {
		fail(usage())
	}
	cmd, args := os.Args[1], os.Args[2:]

	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	var opts options
	var background bool
	fs.StringVar(&opts.name, "name", "", "worktree name (default: derived from the directory)")
	fs.StringVar(&opts.description, "description", "", "what this worktree's change is, for the dashboard")
	fs.BoolVar(&opts.fast, "fast", false, "skip the type and lint checks while building")
	fs.BoolVar(&background, "background", false, "internal: started by another command")
	if err := fs.Parse(args); err != nil {
		os.Exit(2)
	}

	root, err := repoRoot()
	if err != nil {
		fail(err)
	}

	commands := map[string]func() error{
		"frontend":     func() error { return buildFrontend(root, opts, true) },
		"build":        func() error { return buildFrontend(root, opts, false) },
		"backend":      func() error { return runBackend(root, opts) },
		"down":         func() error { return down(root, opts) },
		"prune":        prune,
		"status":       status,
		"serve":        func() error { return serve(root, background) },
		"traefik-down": func() error { return traefikDown(root) },
	}
	run, ok := commands[cmd]
	if !ok {
		fail(usage())
	}
	if err := run(); err != nil {
		var code exitCode
		if errors.As(err, &code) {
			os.Exit(int(code))
		}
		fail(err)
	}
}

func usage() error {
	return errors.New("usage: worktree <frontend|build|backend|down|prune|status|serve|traefik-down> [--name NAME] [--description TEXT] [--fast]")
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}

func repoRoot() (string, error) {
	out, err := exec.Command("git", "rev-parse", "--show-toplevel").Output()
	if err != nil {
		return "", fmt.Errorf("not inside a git checkout: %w", err)
	}
	return strings.TrimSpace(string(out)), nil
}

func currentName(root string, opts options) (string, error) {
	raw := opts.name
	if raw == "" {
		raw = deriveName(root)
	}
	name, ok := sanitizeName(raw)
	if !ok {
		return "", fmt.Errorf("cannot derive a worktree name from %q; pass --name <dns-label>", raw)
	}
	return name, nil
}

// register records the worktree and its routes and makes sure Traefik is up.
func register(root, name, description string) (entry, error) {
	if err := writeSharedRoutes(); err != nil {
		return entry{}, err
	}
	e := entry{Name: name, Path: root, Description: description}
	if previous, ok := findEntry(name); ok && description == "" {
		e.Description = previous.Description
	}
	branch, _ := exec.Command("git", "-C", root, "branch", "--show-current").Output()
	e.Branch = strings.TrimSpace(string(branch))

	routes, err := entryRoutes(e)
	if err != nil {
		return entry{}, err
	}
	if err := writeEntry(e); err != nil {
		return entry{}, err
	}
	if err := os.WriteFile(filepath.Join(routesDir(), name+".yml"), routes, 0o644); err != nil {
		return entry{}, err
	}
	if err := traefikUp(root); err != nil {
		return entry{}, err
	}
	fmt.Printf("Worktree %q: http://%s.localhost\n", name, name)
	warnIfNotLoopback(name)
	return e, nil
}

// warnIfNotLoopback explains the one failure that otherwise looks like "the page just uses the wrong frontend": the
// backend reads the manifest from `<name>.localhost`, which some Linux resolvers do not map to loopback.
func warnIfNotLoopback(name string) {
	host := name + ".localhost"
	addrs, err := net.LookupHost(host)
	for _, addr := range addrs {
		if ip := net.ParseIP(addr); ip != nil && ip.IsLoopback() {
			return
		}
	}
	reason := "does not resolve"
	if err == nil {
		reason = "does not resolve to loopback"
	}
	fmt.Printf("Warning: %s %s on this machine. Add `127.0.0.1 %s` to /etc/hosts or the backend will not find this frontend.\n", host, reason, host)
}

// runChild runs a program in the foreground and passes its exit code on.
func runChild(dir string, env []string, name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Start(); err != nil {
		return err
	}
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(signals)
	go func() {
		for sig := range signals {
			_ = cmd.Process.Signal(sig)
		}
	}()
	err := cmd.Wait()
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitCode(exitErr.ExitCode())
	}
	return err
}

// buildFrontend runs the development build without HMR, the one `pnpm start:noHmr` runs (minus the nx wrapper, which
// only adds a project graph computation per worktree). It writes public/build, which the worktree server serves.
// `--fast` skips the type and lint checks, the costly part when several worktrees build at once.
func buildFrontend(root string, opts options, watch bool) error {
	name, err := currentName(root, opts)
	if err != nil {
		return err
	}
	if _, err := register(root, name, opts.description); err != nil {
		return err
	}
	if err := ensureServe(root); err != nil {
		return err
	}

	args := []string{"exec", "rspack", "build", "--config", "scripts/rspack/rspack.dev.ts"}
	if watch {
		args = append(args, "--watch")
	}
	if opts.fast {
		args = append(args, "--env", "noTsCheck=1", "--env", "noLint=1")
	}
	if watch {
		fmt.Printf("Watching %q. Refresh http://%s.localhost after each rebuild.\n", name, name)
	} else {
		fmt.Printf("Building %q once. Then open http://%s.localhost.\n", name, name)
	}
	return runChild(root, []string{"NODE_ENV=dev"}, "pnpm", args...)
}

// runBackend is a plain `make run` with the hostname settings added, so it keeps the main checkout's data/ and
// conf/custom.ini.
func runBackend(root string, opts options) error {
	name, err := currentName(root, opts)
	if err != nil {
		return err
	}
	if name != mainName {
		return fmt.Errorf("the backend runs from the main checkout (directory \"grafana\"), not from %q", name)
	}
	if _, err := register(root, name, ""); err != nil {
		return err
	}
	return runChild(root, []string{
		fmt.Sprintf("GF_SERVER_HTTP_PORT=%d", backendPort()),
		fmt.Sprintf("GF_SERVER_DOMAIN=%s.localhost", mainName),
		fmt.Sprintf("GF_SERVER_ROOT_URL=http://%s.localhost/", mainName),
		"GF_SECURITY_CSRF_TRUSTED_ORIGINS=*.localhost",
		"GF_LIVE_ALLOWED_ORIGINS=*",
	}, "make", "run")
}

func down(root string, opts options) error {
	name, err := currentName(root, opts)
	if err != nil {
		return err
	}
	removeRegistration(name)
	fmt.Printf("Removed routes for %q.\n", name)
	return nil
}

// staleReason says why a registered worktree can go, or returns "" while it still has a build to serve.
func staleReason(e entry) string {
	if _, err := os.Stat(e.Path); err != nil {
		return "worktree directory is gone"
	}
	if !buildStateOf(e).Built {
		return "it has no build"
	}
	return ""
}

func prune() error {
	removed := 0
	files, _ := filepath.Glob(filepath.Join(registryDir(), "*.json"))
	known := map[string]bool{}
	for _, e := range readRegistry() {
		known[e.Name] = true
		if reason := staleReason(e); reason != "" {
			removeRegistration(e.Name)
			removed++
			fmt.Printf("Removed %q (%s).\n", e.Name, reason)
		}
	}
	for _, file := range files {
		if name := strings.TrimSuffix(filepath.Base(file), ".json"); !known[name] {
			removeRegistration(name)
			removed++
			fmt.Printf("Removed %q (unreadable entry).\n", name)
		}
	}
	if removed == 0 {
		fmt.Println("Nothing to prune.")
	}
	return nil
}

func describeBuild(state buildState) string {
	if !state.Built {
		return "NOT BUILT"
	}
	minutes := int(time.Since(state.BuiltAt).Minutes())
	if minutes < 1 {
		return "built just now"
	}
	return fmt.Sprintf("built %dm ago", minutes)
}

func upOrDown(port int) string {
	if listening(port) {
		return "up"
	}
	return "DOWN"
}

func status() error {
	fmt.Printf("backend (%s): localhost:%d %s\n", mainName, backendPort(), upOrDown(backendPort()))
	fmt.Printf("worktree server: localhost:%d %s\n", servePort, upOrDown(servePort))
	entries := readRegistry()
	if len(entries) == 0 {
		fmt.Println("No worktrees registered. Run `mise run worktree:frontend`.")
		return nil
	}
	for _, e := range entries {
		missing := ""
		if _, err := os.Stat(e.Path); err != nil {
			missing = " (MISSING)"
		}
		fmt.Printf("%s\n  url:      http://%s.localhost\n  build:    %s\n  branch:   %s\n  path:     %s%s\n",
			e.Name, e.Name, describeBuild(buildStateOf(e)), e.Branch, e.Path, missing)
	}
	return nil
}

func traefikDown(root string) error {
	// The server goes first so it stops even when Docker is not running.
	serveStop()
	return compose(root, "down")
}
