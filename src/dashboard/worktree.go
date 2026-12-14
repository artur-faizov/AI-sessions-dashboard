package dashboard

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/artur-faizov/token-monitor/src/provider"
)

// Git worktree of a session's folder, for the tree's "by worktree" grouping:
// Repo is the main worktree's folder (what every linked worktree of the
// repo shares), Wt the worktree's own top folder, Branch its checked-out
// branch (a short commit when detached). Read from the .git files, no git
// process; cached a short while since branches change.
type gitWT struct {
	Repo, Wt, Branch string
	at               time.Time
}

var (
	wtMu    sync.Mutex
	wtCache = map[string]gitWT{}
)

const wtTTL = 30 * time.Second

// worktreeOf finds the git worktree that holds dir; ok false outside git.
// A folder that no longer exists (a removed worktree) still maps by its
// path when it lies in a .worktrees/ or .claude/worktrees/ folder.
func worktreeOf(dir string) (gitWT, bool) {
	if dir == "" {
		return gitWT{}, false
	}
	wtMu.Lock()
	c, hit := wtCache[dir]
	wtMu.Unlock()
	if hit && time.Since(c.at) < wtTTL {
		return c, c.Repo != ""
	}
	w := readWorktree(dir)
	w.at = time.Now()
	wtMu.Lock()
	wtCache[dir] = w
	wtMu.Unlock()
	return w, w.Repo != ""
}

func readWorktree(dir string) gitWT {
	if _, err := os.Stat(dir); err != nil {
		// gone (or unreadable): walking up would land on the main worktree
		if w, ok := worktreeByPath(dir); ok {
			return w
		}
	}
	for d := filepath.Clean(dir); ; {
		g := filepath.Join(d, ".git")
		if fi, err := os.Stat(g); err == nil {
			if fi.IsDir() { // the main worktree
				return gitWT{Repo: d, Wt: d, Branch: headBranch(g)}
			}
			// a linked worktree: ".git" is "gitdir: <repo>/.git/worktrees/<name>"
			b, err := os.ReadFile(g)
			if err != nil {
				break
			}
			gd := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(string(b)), "gitdir:"))
			if !filepath.IsAbs(gd) {
				gd = filepath.Join(d, gd)
			}
			repo := d
			if i := strings.LastIndex(filepath.ToSlash(gd), "/.git/worktrees/"); i >= 0 {
				repo = filepath.FromSlash(filepath.ToSlash(gd)[:i])
			}
			return gitWT{Repo: repo, Wt: d, Branch: headBranch(gd)}
		}
		up := filepath.Dir(d)
		if up == d {
			break
		}
		d = up
	}
	w, _ := worktreeByPath(dir)
	return w
}

// worktreeByPath maps a folder named like a worktree (<repo>/.worktrees/<name>,
// <repo>/.claude/worktrees/<name>) without reading git; the name stands for
// the branch.
func worktreeByPath(dir string) (gitWT, bool) {
	p := filepath.ToSlash(dir)
	for _, m := range []string{"/.worktrees/", "/.claude/worktrees/"} {
		if i := strings.Index(p, m); i >= 0 {
			name := strings.SplitN(p[i+len(m):], "/", 2)[0]
			return gitWT{Repo: filepath.FromSlash(p[:i]), Wt: filepath.FromSlash(p[:i+len(m)] + name), Branch: name}, true
		}
	}
	return gitWT{}, false
}

// headBranch reads HEAD in a git dir: the branch name, or a short commit.
func headBranch(gitDir string) string {
	b, err := os.ReadFile(filepath.Join(gitDir, "HEAD"))
	if err != nil {
		return ""
	}
	h := strings.TrimSpace(string(b))
	if r, ok := strings.CutPrefix(h, "ref: refs/heads/"); ok {
		return r
	}
	if len(h) > 7 {
		h = h[:7]
	}
	return h
}

// markWorktrees sets Repo/Wt/Branch on the root sessions (children share
// their root's folder in the tree).
func markWorktrees(roots []*provider.SessionNode) {
	for _, n := range roots {
		if w, ok := worktreeOf(n.Dir); ok {
			n.Repo, n.Wt, n.Branch = w.Repo, w.Wt, w.Branch
		}
	}
}
