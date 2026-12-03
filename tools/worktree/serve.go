package main

import (
	"errors"
	"fmt"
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

func pidFile() string { return filepath.Join(homeDir(), "serve.pid") }
func logFile() string { return filepath.Join(homeDir(), "serve.log") }

// serve runs the frontend CDN in the foreground.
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

	srv := &http.Server{Handler: http.HandlerFunc(serveCDN), ReadHeaderTimeout: 10 * time.Second}
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-stop
		_ = srv.Close()
	}()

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
