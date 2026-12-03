// Command worktree runs several frontend branches against one shared backend, behind one shared Traefik. It is driven
// by `mise run worktree:*`; see devenv/worktrees/README.md.
//
// The backend always runs from the main checkout (`backend`). Every worktree builds its own frontend into its own
// `public/build` (`frontend` watches, `build` builds once; any other build works too), and the worktree server
// (`serve`) serves each worktree's `public/` folder under its own `grafana-<name>.localhost` origin. State lives in
// ~/.grafana-worktrees: a registry entry per worktree and one Traefik file.
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
)

type options struct{ name string }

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
	fs.StringVar(&opts.name, "name", "", "worktree name (default: derived from the directory)")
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
		"serve":        func() error { return serve(root) },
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
	return errors.New("usage: worktree <frontend|build|backend|down|serve|traefik-down> [--name NAME]")
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}

func repoRoot() (string, error) {
	root, err := git(".", "rev-parse", "--show-toplevel")
	if err != nil {
		return "", fmt.Errorf("not inside a git checkout: %w", err)
	}
	return root, nil
}

func currentName(root string, opts options) (string, error) {
	raw := opts.name
	if raw == "" {
		raw = deriveName(root)
	}
	name, ok := sanitizeName(raw)
	if !ok {
		return "", fmt.Errorf("cannot use %q as a worktree name (empty or reserved); pass --name <dns-label>", raw)
	}
	return name, nil
}

// register records the worktree and makes sure Traefik is up.
func register(root, name string) error {
	if err := writeRoutes(); err != nil {
		return err
	}
	if err := writeEntry(entry{Name: name, Path: root}); err != nil {
		return err
	}
	if err := traefikUp(root); err != nil {
		return err
	}
	fmt.Printf("Worktree %q: http://%s\n", name, hostFor(name))
	return nil
}

// runChild runs a program in the foreground and passes its exit code on.
func runChild(dir string, env []string, name string, args ...string) error {
	// #nosec G204 -- runs the commands this tool is told to (pnpm, make) with arguments it builds itself.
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
func buildFrontend(root string, opts options, watch bool) error {
	name, err := currentName(root, opts)
	if err != nil {
		return err
	}
	if err := register(root, name); err != nil {
		return err
	}
	if err := ensureServe(root); err != nil {
		return err
	}

	args := []string{"exec", "rspack", "build", "--config", "scripts/rspack/rspack.dev.ts"}
	if watch {
		args = append(args, "--watch")
	}
	if watch {
		fmt.Printf("Watching %q. Refresh http://%s after each rebuild.\n", name, hostFor(name))
	} else {
		fmt.Printf("Building %q once. Then open http://%s.\n", name, hostFor(name))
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
	if err := register(root, name); err != nil {
		return err
	}
	return runChild(root, []string{
		fmt.Sprintf("GF_SERVER_HTTP_PORT=%d", backendPort()),
		"GF_SERVER_DOMAIN=" + hostFor(mainName),
		fmt.Sprintf("GF_SERVER_ROOT_URL=http://%s/", hostFor(mainName)),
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

func traefikDown(root string) error {
	// The server goes first so it stops even when Docker is not running.
	serveStop()
	return compose(root, "down")
}
