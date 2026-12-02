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

// branchOf is the checked-out branch of a worktree, or "" on a detached HEAD or a missing directory.
func branchOf(dir string) string {
	branch, _ := git(dir, "branch", "--show-current")
	return branch
}
