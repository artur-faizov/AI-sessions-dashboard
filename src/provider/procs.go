package provider

import (
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ProcDirs is OpenDirs; tests replace it to stay independent of the host's processes.
var ProcDirs = OpenDirs

// procTTL bounds how old a cached /proc scan may be. One scan serves every
// provider and every nearby rebuild: reading hundreds of /proc files is the
// bulk of an idle tree build, and the process list rarely changes within a
// second. A tool starting or stopping is picked up once the TTL expires.
const procTTL = time.Second

// procInfo is one process read from /proc. comm and argv are both kept because
// a process matches a name on either (comm is the truncated thread name, argv
// the executable basename).
type procInfo struct {
	pid   string
	comm  string
	argv  string
	cwd   string
	ppid  string
	start int64 // clock ticks since boot, -1 when unreadable
}

func (p *procInfo) named(name string) bool {
	return p.comm == name || p.argv == name
}

// procSnap is one cached scan of /proc, immutable after publication.
type procSnap struct {
	at    time.Time
	boot  int64
	ok    bool // /proc was readable
	procs []procInfo
}

var (
	procMu    sync.Mutex
	procCache *procSnap
	procScan  = scanProcs // tests wrap it to count scans
)

// procs returns the cached /proc scan, refreshing it when older than procTTL.
func procs() *procSnap {
	procMu.Lock()
	defer procMu.Unlock()
	if procCache != nil && time.Since(procCache.at) < procTTL {
		return procCache
	}
	procCache = procScan()
	return procCache
}

// scanProcs reads every numeric /proc entry once: name (comm and argv[0]),
// working directory, parent pid and start time.
func scanProcs() *procSnap {
	s := &procSnap{at: time.Now(), boot: bootMS()}
	ents, err := os.ReadDir("/proc")
	if err != nil {
		return s
	}
	s.ok = true
	for _, e := range ents {
		if _, err := strconv.Atoi(e.Name()); err != nil {
			continue
		}
		base := filepath.Join("/proc", e.Name())
		pi := procInfo{pid: e.Name(), start: -1}
		if b, err := os.ReadFile(filepath.Join(base, "comm")); err == nil {
			pi.comm = strings.TrimSpace(string(b))
		}
		if b, err := os.ReadFile(filepath.Join(base, "cmdline")); err == nil {
			argv0, _, _ := strings.Cut(string(b), "\x00")
			pi.argv = filepath.Base(argv0)
		}
		pi.cwd, _ = os.Readlink(filepath.Join(base, "cwd"))
		pi.ppid, pi.start = procStat(base)
		s.procs = append(s.procs, pi)
	}
	return s
}

// OpenDirs counts running processes per working directory, for processes named name
// (matched on /proc comm or argv[0] basename). It returns nil whenever the
// answer is unreliable — no /proc, unreadable entries only, or no matching
// process at all — so callers fall back to the recency heuristic.
func OpenDirs(name string) map[string]int {
	s := procs()
	if !s.ok {
		return nil
	}
	dirs := map[string]int{}
	for _, p := range s.procs {
		if p.named(name) && p.cwd != "" {
			dirs[p.cwd]++
		}
	}
	if len(dirs) == 0 {
		return nil
	}
	return dirs
}

// DropClosed deactivates root sessions (and their subtrees) that no running
// process accounts for: in each directory only as many of the most recently
// updated active roots stay live as there are processes there. A nil dirs
// (detection unavailable) leaves everything untouched.
func DropClosed(roots []*SessionNode, dirs map[string]int) {
	if dirs == nil {
		return
	}
	byDir := map[string][]*SessionNode{}
	for _, r := range roots {
		if r.Active {
			byDir[r.Dir] = append(byDir[r.Dir], r)
		}
	}
	var off func(n *SessionNode)
	off = func(n *SessionNode) {
		n.Active = false
		for _, c := range n.Children {
			off(c)
		}
	}
	for dir, rs := range byDir {
		sort.Slice(rs, func(i, j int) bool { return rs[i].Updated > rs[j].Updated })
		for i := dirs[dir]; i < len(rs); i++ {
			off(rs[i])
		}
	}
}

// ProcChildren is ChildStarts; tests replace it to stay independent of the host's processes.
var ProcChildren = ChildStarts

// clkTck is USER_HZ, the unit of /proc/<pid>/stat starttime (100 on Linux).
const clkTck = 100

// ChildStarts lists, per working directory of the processes named name, the
// start times (unix ms) of their direct children: a tool's command shows up
// as a child that started after the tool did, while long-lived children (LSP,
// MCP servers) started earlier. A directory with such a process but no
// children maps to an empty slice. It returns nil when /proc is unavailable.
func ChildStarts(name string) map[string][]int64 {
	s := procs()
	if !s.ok || s.boot == 0 {
		return nil
	}
	owners := map[string]string{} // pid of a process named name -> its cwd
	for _, p := range s.procs {
		if p.named(name) && p.cwd != "" {
			owners[p.pid] = p.cwd
		}
	}
	out := map[string][]int64{}
	for _, cwd := range owners {
		out[cwd] = []int64{}
	}
	for _, p := range s.procs {
		if p.named(name) {
			continue
		}
		if cwd, ok := owners[p.ppid]; ok && p.start >= 0 {
			out[cwd] = append(out[cwd], s.boot+p.start*1000/clkTck)
		}
	}
	return out
}

// bootMS is the boot time (unix ms) from /proc/stat, 0 when unreadable.
func bootMS() int64 {
	b, err := os.ReadFile("/proc/stat")
	if err != nil {
		return 0
	}
	for _, ln := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(ln, "btime "); ok {
			n, _ := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
			return n * 1000
		}
	}
	return 0
}

// procStat reads the parent pid and the start time (clock ticks since boot)
// from /proc/<pid>/stat; ppid is "" and start -1 when unreadable. The comm
// field may hold spaces and parens, so fields are counted after the last ')'.
func procStat(base string) (ppid string, start int64) {
	b, err := os.ReadFile(filepath.Join(base, "stat"))
	if err != nil {
		return "", -1
	}
	s := string(b)
	i := strings.LastIndexByte(s, ')')
	if i < 0 {
		return "", -1
	}
	f := strings.Fields(s[i+1:]) // f[0] is field 3 (state)
	if len(f) < 20 {
		return "", -1
	}
	start, err = strconv.ParseInt(f[19], 10, 64)
	if err != nil {
		return "", -1
	}
	return f[1], start
}
