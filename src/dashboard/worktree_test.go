package dashboard

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReadWorktree(t *testing.T) {
	root := t.TempDir()
	repo := filepath.Join(root, "repo")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(filepath.Join(repo, ".git", "worktrees", "fix"), 0o755))
	must(os.WriteFile(filepath.Join(repo, ".git", "HEAD"), []byte("ref: refs/heads/master\n"), 0o644))
	must(os.WriteFile(filepath.Join(repo, ".git", "worktrees", "fix", "HEAD"), []byte("ref: refs/heads/fix/thing\n"), 0o644))
	wt := filepath.Join(repo, ".worktrees", "fix")
	must(os.MkdirAll(filepath.Join(wt, "src"), 0o755))
	must(os.WriteFile(filepath.Join(wt, ".git"), []byte("gitdir: "+filepath.Join(repo, ".git", "worktrees", "fix")+"\n"), 0o644))

	for _, c := range []struct{ dir, repo, wt, branch string }{
		{filepath.Join(repo), repo, repo, "master"},
		{filepath.Join(wt, "src"), repo, wt, "fix/thing"},
		// removed worktree: mapped by its path
		{filepath.Join(repo, ".claude", "worktrees", "gone"), repo, filepath.Join(repo, ".claude", "worktrees", "gone"), "gone"},
	} {
		w := readWorktree(c.dir)
		if w.Repo != c.repo || w.Wt != c.wt || w.Branch != c.branch {
			t.Errorf("%s: got %+v, want %s %s %s", c.dir, w, c.repo, c.wt, c.branch)
		}
	}
	if w := readWorktree(filepath.Join(root, "plain")); w.Repo != "" {
		t.Errorf("outside git: %+v", w)
	}
}
