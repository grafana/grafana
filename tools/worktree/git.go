package main

import (
	"os/exec"
	"strings"
)

// git runs a git command in dir and returns its trimmed output.
func git(dir string, args ...string) (string, error) {
	// #nosec G204 -- git, with arguments this program builds; none come from a request.
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).Output()
	return strings.TrimSpace(string(out)), err
}
