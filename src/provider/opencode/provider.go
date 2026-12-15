// Package opencode serves the dashboard from an opencode sqlite database.
package opencode

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/artur-faizov/token-monitor/src/provider"
)

// Provider reads a runtime-switchable, read-only opencode sqlite DB.
type Provider struct {
	mu      sync.RWMutex
	path    string
	gen     int     // bumped on every path switch
	pool    *sql.DB // one pool per generation; nil until the path validates
	cliPath string  // the --db override, kept for Candidates
	cache   callCache

	verMu   sync.Mutex
	verGate statKey            // db+wal signature the fingerprints were built at
	vers    map[string]sessVer // batch fingerprints, reused while the DB is unchanged
}

// statKey signatures the database and its WAL so a rebuild can tell whether
// anything was written since the last fingerprint pass. Any commit grows or
// touches the WAL; a checkpoint touches the main file.
type statKey struct {
	dbM, dbS, walM, walS int64
}

func statKeyOf(path string) statKey {
	var k statKey
	if fi, err := os.Stat(path); err == nil {
		k.dbM, k.dbS = fi.ModTime().UnixNano(), fi.Size()
	}
	if fi, err := os.Stat(path + "-wal"); err == nil {
		k.walM, k.walS = fi.ModTime().UnixNano(), fi.Size()
	}
	return k
}

// versions returns batch session fingerprints, recomputing them only when the
// database or its WAL changed since the last pass; an idle rebuild reuses the
// cached map without any fingerprint query. It runs inside withPool, so the
// caller passes the path: taking p.mu again here would deadlock against a
// SetDataPath waiting for the write lock.
func (p *Provider) versions(pool *sql.DB, path string) (map[string]sessVer, error) {
	key := statKeyOf(path)
	p.verMu.Lock()
	defer p.verMu.Unlock()
	if p.vers != nil && p.verGate == key {
		return p.vers, nil
	}
	st, err := openStore(pool)
	if err != nil {
		return nil, err
	}
	v, err := st.batchVersions()
	if err != nil {
		return nil, err
	}
	p.vers, p.verGate = v, key
	return v, nil
}

// clearVers drops the cached fingerprints (after a path switch).
func (p *Provider) clearVers() {
	p.verMu.Lock()
	p.vers = nil
	p.verMu.Unlock()
}

var _ provider.Provider = (*Provider)(nil)
var _ provider.SettledProvider = (*Provider)(nil)

// New resolves the DB path (cliDBPath → DB_PATH env → OS defaults) and returns
// a provider pointed at it. A missing DB is not an error: the path stays the
// first candidate and the UI lets the user pick another.
func New(cliDBPath string) *Provider {
	p := &Provider{cliPath: cliDBPath}
	path, found := resolveDB(cliDBPath)
	valid := ""
	if found {
		valid = path
	}
	p.reset(path, valid)
	return p
}

// swap installs a new path and pool, drops the caches and closes the old
// pool. It must be called without p.mu held.
func (p *Provider) swap(path string, pool *sql.DB) {
	p.mu.Lock()
	old := p.pool
	p.path, p.pool = path, pool
	p.gen++
	p.cache.clear()
	p.clearVers()
	p.mu.Unlock()
	if old != nil {
		old.Close()
	}
}

// reset swaps the active database; validPath non-empty opens the pool.
func (p *Provider) reset(path, validPath string) {
	var pool *sql.DB
	if validPath != "" {
		pool, _ = sql.Open("sqlite", provider.RODSN(validPath))
	}
	p.swap(path, pool)
}

func (p *Provider) current() (string, *sql.DB, int) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.path, p.pool, p.gen
}

// ensurePool lazily opens the pool for the current path (e.g. the DB file
// appeared after startup).
func (p *Provider) ensurePool() {
	path, pool, _ := p.current()
	if path == "" || pool != nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.pool == nil && p.path != "" {
		if np, err := sql.Open("sqlite", provider.RODSN(p.path)); err == nil {
			p.pool = np
		}
	}
}

// withPool runs fn holding the read lock, so a concurrent SetDataPath cannot
// close the pool mid-request: each read is served entirely by one generation.
func (p *Provider) withPool(fn func(*sql.DB) error) error {
	p.ensurePool()
	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.pool == nil {
		return errDBNotOpen
	}
	return fn(p.pool)
}

func (p *Provider) Name() string { return "opencode" }

// Available reports whether the current DB validates; the error names the path.
func (p *Provider) Available() error {
	path, _, _ := p.current()
	if path == "" {
		resolved, found := resolveDB(p.cliPath)
		if found {
			return nil
		}
		return errors.New("file not found: " + resolved)
	}
	if ok, msg := validateDB(path); !ok {
		return errors.New(msg)
	}
	return nil
}

func (p *Provider) DataPath() string {
	path, _, _ := p.current()
	return path
}

// DefaultPath is the autodetected DB: the first valid candidate, else the first one.
func (p *Provider) DefaultPath() string {
	path, _ := resolveDB(p.cliPath)
	return path
}

func (p *Provider) FatalWhenMissing() bool { return false }
func (p *Provider) PathSwitchable() bool   { return true }

// Candidates lists autodetected DB paths: --db, DB_PATH, then OS defaults.
func (p *Provider) Candidates() []string {
	return dbCandidates(p.cliPath, os.Getenv("DB_PATH"))
}

// SetDataPath validates path as an opencode DB and switches to it. On failure
// the previous path stays active and the error names the rejected path.
// A directory stands for the opencode.db inside it (the settings Browse…
// picks directories).
func (p *Provider) SetDataPath(path string) error {
	if path == "" {
		path = p.DefaultPath()
	}
	if info, err := os.Stat(path); err == nil && info.IsDir() {
		path = filepath.Join(path, "opencode.db")
	}
	ok, msg := validateDB(path)
	if !ok {
		if path != "" && !strings.Contains(msg, path) {
			msg = path + ": " + msg
		}
		return errors.New(msg)
	}
	pool, err := sql.Open("sqlite", provider.RODSN(path))
	if err != nil {
		return errors.New(path + ": " + err.Error())
	}
	p.swap(path, pool)
	return nil
}

func (p *Provider) BuildTree(nowMS int64) ([]*provider.SessionNode, error) {
	return p.BuildTreeBeats(nowMS, provider.DefaultBeatsFrom(nowMS))
}

func (p *Provider) BuildTreeBeats(nowMS, beatsFrom int64) (out []*provider.SessionNode, err error) {
	err = p.withPool(func(pool *sql.DB) error {
		vers, err := p.versions(pool, p.path) // p.mu is read-locked by withPool
		if err != nil {
			return err
		}
		out, err = buildTree(pool, nowMS, beatsFrom, &p.cache, vers)
		return err
	})
	return out, err
}

func (p *Provider) SessionPrompt(sid string) (out []string, err error) {
	err = p.withPool(func(pool *sql.DB) error {
		out, err = sessionPrompt(pool, sid)
		return err
	})
	return out, err
}

func (p *Provider) SessionCalls(sid string) (out []provider.CallRec, err error) {
	err = p.withPool(func(pool *sql.DB) error {
		st, err := openStore(pool)
		if err != nil {
			return err
		}
		f, err := sessionFactsCached(st, sid, &p.cache)
		out = f.calls
		return err
	})
	return out, err
}

func (p *Provider) SessionSegments(sid string) (out []provider.Seg, err error) {
	err = p.withPool(func(pool *sql.DB) error {
		out, err = sessionSegments(pool, sid, time.Now().UnixMilli())
		return err
	})
	return out, err
}

func (p *Provider) CallTrigger(mid string) (out *provider.TriggerResp, err error) {
	err = p.withPool(func(pool *sql.DB) error {
		out, err = callTrigger(pool, mid)
		return err
	})
	return out, err
}

// SessionTriggers resolves the triggers of all the given calls of one session
// with a single read of its messages (CallTrigger reads them all per call).
func (p *Provider) SessionTriggers(sid string, calls []provider.CallRec) (out map[string]*provider.TriggerResp, err error) {
	mids := make([]string, len(calls))
	for i, c := range calls {
		mids[i] = c.Mid
	}
	err = p.withPool(func(pool *sql.DB) error {
		out, err = sessionTriggers(pool, sid, mids)
		return err
	})
	return out, err
}

// CallSettled reports whether the call finished for good: a call is recorded
// only once its assistant message carries tokens, and End is the message's
// completion time, so its texts will not change anymore.
func (p *Provider) CallSettled(c provider.CallRec) bool { return c.End > 0 }
