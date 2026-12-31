// Command worktree runs several frontend branches against one shared backend, behind one shared Traefik. It is driven
// by `mise run worktree:*`; see devenv/worktrees/README.md.
//
// The backend always runs from the main checkout (`backend`). Every worktree builds its own frontend into its own
// `public/build` (`frontend` watches, `build` builds once; any other build works too), and the worktree server
// (`serve`) serves each worktree's `public/` folder under its own `grafana-<name>.localhost` origin. State lives in
// ~/.grafana-worktrees: one Traefik file. Worktrees are the ones `git worktree list` reports.
package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
)

// exitCode is returned by commands that run another program, so its exit code becomes ours.
type exitCode int

func (e exitCode) Error() string { return fmt.Sprintf("exit status %d", int(e)) }

func main() {
	if len(os.Args) < 2 {
		fail(usage())
	}
	cmd := os.Args[1]

	root, err := repoRoot()
	if err != nil {
		fail(err)
	}

	commands := map[string]func() error{
		"frontend":     func() error { return buildFrontend(root, true) },
		"build":        func() error { return buildFrontend(root, false) },
		"backend":      func() error { return runBackend(root) },
		"serve":        serve,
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
	return errors.New("usage: worktree <frontend|build|backend|serve|traefik-down>")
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

// currentName names the worktree after its directory, the same way the worktree server finds it.
func currentName(root string) (string, error) {
	name, ok := sanitizeName(deriveName(root))
	if !ok {
		return "", fmt.Errorf("cannot use the directory name of %q as a worktree name (empty or reserved)", root)
	}
	return name, nil
}

// start makes sure Traefik is up and says where the worktree is served.
func start(root, name string) error {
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
func buildFrontend(root string, watch bool) error {
	name, err := currentName(root)
	if err != nil {
		return err
	}
	if err := start(root, name); err != nil {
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
func runBackend(root string) error {
	name, err := currentName(root)
	if err != nil {
		return err
	}
	if name != mainName {
		return fmt.Errorf("the backend runs from the main checkout (directory \"grafana\"), not from %q", name)
	}
	if err := start(root, name); err != nil {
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

func traefikDown(root string) error {
	// The server goes first so it stops even when Docker is not running.
	serveStop()
	return compose(root, "down")
}
