package fakegh

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git %v: %v", args, err)
	}
	return strings.TrimSpace(string(out))
}

// newRemote is a bare Git remote holding one commit on main.
func newRemote(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	remote := filepath.Join(root, "origin.git")
	runGit(t, root, "init", "--quiet", "--bare", "--initial-branch=main", remote)
	seed := filepath.Join(root, "seed")
	runGit(t, root, "init", "--quiet", "--initial-branch=main", seed)
	runGit(t, seed, "commit", "--quiet", "--allow-empty", "-m", "init")
	runGit(t, seed, "push", "--quiet", remote, "main")
	return remote
}

func TestRepoClone(t *testing.T) {
	gh := Install(t, "machinist-bot")
	root := t.TempDir()
	remote := newRemote(t)
	gh.SetRemote(remote)

	cases := []struct {
		name string
		args []string
		dir  string
	}{
		// gh's own flags sit before --; only what follows reaches git.
		{"gh flags before the separator", []string{"repo", "clone", "owner/repo", "work", "--no-upstream", "--", "--quiet"}, "work"},
		{"no flags at all", []string{"repo", "clone", "owner/repo", "plain"}, "plain"},
		{"git flags only", []string{"repo", "clone", "owner/repo", "quiet", "--", "--quiet"}, "quiet"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cmd := exec.Command("gh", tc.args...)
			cmd.Dir = root
			out, err := cmd.Output()
			if err != nil {
				t.Fatalf("gh %v: %v: %s", tc.args, err, out)
			}
			sha := runGit(t, filepath.Join(root, tc.dir), "rev-list", "-n", "1", "main")
			if sha == "" {
				t.Fatalf("clone of %s has no main commit", tc.dir)
			}
			if len(gh.Calls()) == 0 {
				t.Fatal("the clone never reached the fake gh")
			}
			if _, err := os.Stat(filepath.Join(root, tc.dir, ".git")); err != nil {
				t.Fatalf("%s is not a git repository: %v", tc.dir, err)
			}
		})
	}
}
