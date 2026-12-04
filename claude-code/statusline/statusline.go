// Package statusline is the Claude Code status line command of the AI Sessions
// Dashboard: `dashboard statusline`. Claude Code runs it after each change,
// passing the session's JSON on stdin; it asks the running dashboard for that
// session and prints one compact line: context, cost including subagents,
// tokens, running subagents and a link to the session in the dashboard.
//
// It never fails: without a dashboard (or within the time limit) it prints
// what Claude Code itself passed, and always exits 0.
package statusline

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// URLEnv names the dashboard's base URL (else localhost:8787…8807 is probed).
const URLEnv = "AI_SESSIONS_URL"

const (
	portTries    = 21 // the dashboard takes the next free port up to +20
	defaultLimit = 300 * time.Millisecond
)

var defaultPort = 8787 // a var for tests

// input is the part of Claude Code's status line JSON used here.
type input struct {
	SessionID string `json:"session_id"`
	Model     struct {
		DisplayName string `json:"display_name"`
	} `json:"model"`
	ContextWindow struct {
		TotalInputTokens  *int64   `json:"total_input_tokens"`
		ContextWindowSize *int64   `json:"context_window_size"`
		UsedPercentage    *float64 `json:"used_percentage"`
	} `json:"context_window"`
}

type sums struct {
	In     int64 `json:"in"`
	Out    int64 `json:"out"`
	Reason int64 `json:"reason"`
	Cr     int64 `json:"cr"`
	Cw     int64 `json:"cw"`
}

func (s sums) get(k string) int64 {
	switch k {
	case "in":
		return s.In
	case "out":
		return s.Out
	case "reason":
		return s.Reason
	case "cr":
		return s.Cr
	case "cw":
		return s.Cw
	}
	return 0
}

func (s sums) total() int64 { return s.In + s.Out + s.Reason + s.Cr + s.Cw }

// node is a session of /api/session/<id> (the fields used here).
type node struct {
	ID       string           `json:"id"`
	MaxCtx   int64            `json:"maxctx"`
	Active   bool             `json:"active"`
	State    string           `json:"state"`
	Children []*node          `json:"children"`
	Subtree  *sums            `json:"subtree"`
	ByModel  map[string]*sums `json:"bymodel"`
}

type priceField struct {
	On    bool    `json:"on"`
	Price float64 `json:"price"`
}

// prices is /api/prices: $ per 1M tokens, global and per-model overrides.
type prices struct {
	Cost  map[string]priceField         `json:"cost"`
	MCost map[string]map[string]float64 `json:"mcost"`
}

var kinds = []string{"in", "out", "reason", "cw", "cr"}

// costOf prices token sums; model "" or without overrides uses global prices.
func (p *prices) costOf(t *sums, model string) float64 {
	if t == nil {
		return 0
	}
	o := p.MCost[model]
	c := 0.0
	for _, k := range kinds {
		f := p.Cost[k]
		if !f.On {
			continue
		}
		price := f.Price
		if v, ok := o[k]; ok {
			price = v
		}
		c += float64(t.get(k)) / 1e6 * price
	}
	return c
}

// nodeCost is the page's costNode: per-model subtree sums when present, else
// the subtree at global prices.
func (p *prices) nodeCost(n *node) float64 {
	if len(n.ByModel) > 0 {
		c := 0.0
		for m, t := range n.ByModel {
			c += p.costOf(t, m)
		}
		return c
	}
	return p.costOf(n.Subtree, "")
}

type options struct {
	base    string        // dashboard URL; "" = probe localhost ports
	link    string        // osc8 | url | none
	color   bool          // ANSI colors
	limit   time.Duration // whole run, HTTP included
	columns int           // terminal width (COLUMNS), 0 = unknown
}

// Main runs the status line: reads Claude Code's JSON from stdin, prints one
// line to stdout. args are the ones after "statusline". Always returns 0.
func Main(stdin io.Reader, stdout io.Writer, args []string, getenv func(string) string) int {
	fs := flag.NewFlagSet("statusline", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	base := fs.String("url", getenv(URLEnv), "dashboard URL")
	link := fs.String("link", "osc8", "osc8 | url | none")
	noColor := fs.Bool("no-color", getenv("NO_COLOR") != "", "plain text")
	limit := fs.Duration("timeout", defaultLimit, "time limit")
	fs.Parse(args) // a bad flag keeps the defaults: the line must still print
	cols, _ := strconv.Atoi(getenv("COLUMNS"))
	opt := options{base: strings.TrimRight(*base, "/"), link: *link, color: !*noColor, limit: *limit, columns: cols}

	var in input
	b, _ := io.ReadAll(io.LimitReader(stdin, 4<<20))
	json.Unmarshal(b, &in)

	ctx, cancel := context.WithTimeout(context.Background(), opt.limit)
	defer cancel()
	d := fetch(ctx, opt.base, in.SessionID)
	fmt.Fprintln(stdout, render(in, d, opt))
	return 0
}

// data is what the dashboard told about the session.
type data struct {
	base   string // dashboard URL, "" = not reachable
	node   *node  // nil = session not found (or too slow)
	prices *prices
}

var client = &http.Client{}

func getJSON(ctx context.Context, u string, v any) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return 0, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return resp.StatusCode, nil
	}
	return resp.StatusCode, json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(v)
}

// probe fetches the prices from base; ok only if it looks like the dashboard.
func probe(ctx context.Context, base string) (*prices, bool) {
	var p prices
	code, err := getJSON(ctx, base+"/api/prices", &p)
	if err != nil || code != http.StatusOK {
		return nil, false
	}
	_, ok := p.Cost["in"]
	return &p, ok
}

// findDashboard returns the URL and prices of the dashboard: base when given,
// else the lowest localhost port of 8787…8807 that answers like it. Ports are
// probed at once; a refused connection fails at once.
func findDashboard(ctx context.Context, base string) (string, *prices) {
	if base != "" {
		if p, ok := probe(ctx, base); ok {
			return base, p
		}
		return "", nil
	}
	type res struct {
		i int
		p *prices
	}
	ch := make(chan res, portTries)
	cctx, cancel := context.WithCancel(ctx)
	defer cancel()
	for i := 0; i < portTries; i++ {
		go func(i int) {
			p, ok := probe(cctx, "http://localhost:"+strconv.Itoa(defaultPort+i))
			if !ok {
				p = nil
			}
			ch <- res{i, p}
		}(i)
	}
	got := make([]*prices, portTries)
	done := make([]bool, portTries)
	for n := 0; n < portTries; n++ {
		r := <-ch
		got[r.i], done[r.i] = r.p, true
		// the lowest port that answered wins once every lower one has failed
		for i := 0; i < portTries && done[i]; i++ {
			if got[i] != nil {
				return "http://localhost:" + strconv.Itoa(defaultPort+i), got[i]
			}
		}
	}
	return "", nil
}

func fetch(ctx context.Context, base, sessionID string) data {
	u, p := findDashboard(ctx, base)
	d := data{base: u, prices: p}
	if u == "" || sessionID == "" {
		return d
	}
	var r struct {
		Session *node `json:"session"`
	}
	if code, err := getJSON(ctx, u+"/api/session/"+url.PathEscape("claude:"+sessionID), &r); err == nil && code == http.StatusOK {
		d.node = r.Session
	}
	return d
}

// seg is one part of the line: its plain text, its styled form, and how
// readily it is dropped when the line is too wide (higher goes first).
type seg struct {
	text, styled string
	drop         int
}

const (
	reset  = "\x1b[0m"
	dim    = "\x1b[2m"
	green  = "\x1b[32m"
	yellow = "\x1b[33m"
	cyan   = "\x1b[36m"
)

func render(in input, d data, opt options) string {
	paint := func(color, s string) string {
		if !opt.color || color == "" {
			return s
		}
		return color + s + reset
	}
	var segs []seg
	add := func(drop int, color, s string) { segs = append(segs, seg{s, paint(color, s), drop}) }

	if ctx := contextText(in, d.node); ctx != "" {
		add(0, "", ctx)
	}
	if d.node != nil {
		if d.prices != nil {
			add(0, green, "$"+money(d.prices.nodeCost(d.node)))
		}
		if d.node.Subtree != nil {
			add(2, "", tokens(d.node.Subtree.total())+" tok")
		}
		if s, st := subagents(d.node); s != "" {
			color := ""
			if st["ask"]+st["perm"] > 0 {
				color = yellow
			} else if st["busy"] > 0 {
				color = cyan
			}
			add(1, color, s)
		}
	}
	switch {
	case d.base == "":
		add(1, dim, "dashboard off")
	case in.SessionID != "" && opt.link != "none":
		href := d.base + "/#session=" + url.QueryEscape("claude:"+in.SessionID)
		if d.node == nil {
			add(1, dim, "not in dashboard yet")
		}
		if opt.link == "url" {
			add(3, dim, href)
		} else {
			text := "dashboard ↗"
			segs = append(segs, seg{text, "\x1b]8;;" + href + "\a" + paint(dim, text) + "\x1b]8;;\a", 3})
		}
	}
	if len(segs) == 0 {
		add(0, "", "AI Sessions")
	}
	segs = fit(segs, opt.columns-4)

	sep := paint(dim, " · ")
	out := make([]string, len(segs))
	for i, s := range segs {
		out[i] = s.styled
	}
	return strings.Join(out, sep)
}

// fit drops segments, the most droppable first, until the line is at most
// width columns (width <= 0: no limit). The first segment always stays.
func fit(segs []seg, width int) []seg {
	if width <= 0 {
		return segs
	}
	for len(segs) > 1 {
		w := 3 * (len(segs) - 1)
		for _, s := range segs {
			w += utf8.RuneCountInString(s.text)
		}
		if w <= width {
			break
		}
		worst := 1
		for i := 1; i < len(segs); i++ {
			if segs[i].drop >= segs[worst].drop {
				worst = i
			}
		}
		segs = append(segs[:worst:worst], segs[worst+1:]...)
	}
	return segs
}

// contextText is the live context from Claude Code ("ctx 45k/200k 23%"),
// else the session's largest context seen by the dashboard ("ctx max 120k").
func contextText(in input, n *node) string {
	cw := in.ContextWindow
	if cw.TotalInputTokens != nil && *cw.TotalInputTokens > 0 {
		s := "ctx " + tokens(*cw.TotalInputTokens)
		if cw.ContextWindowSize != nil && *cw.ContextWindowSize > 0 {
			s += "/" + tokens(*cw.ContextWindowSize)
		}
		if cw.UsedPercentage != nil {
			s += " " + strconv.Itoa(int(*cw.UsedPercentage)) + "%"
		}
		return s
	}
	if n != nil && n.MaxCtx > 0 {
		return "ctx max " + tokens(n.MaxCtx)
	}
	return ""
}

// subagents describes the session's subagents: the running ones by state
// ("2 subagents: 1 busy, 1 perm"), else how many there were ("5 subagents").
func subagents(n *node) (string, map[string]int) {
	st := map[string]int{}
	total, active := 0, 0
	var walk func(*node)
	walk = func(p *node) {
		for _, c := range p.Children {
			total++
			if c.Active {
				active++
				s := c.State
				if s == "" {
					s = "busy"
				}
				st[s]++
			}
			walk(c)
		}
	}
	walk(n)
	if total == 0 {
		return "", st
	}
	word := "subagents"
	if active == 1 || (active == 0 && total == 1) {
		word = "subagent"
	}
	if active == 0 {
		return strconv.Itoa(total) + " " + word, st
	}
	var parts []string
	for _, k := range []string{"busy", "ask", "perm", "idle"} {
		if st[k] > 0 {
			parts = append(parts, strconv.Itoa(st[k])+" "+k)
		}
	}
	return strconv.Itoa(active) + " " + word + ": " + strings.Join(parts, ", "), st
}

// tokens formats a count: 950, 1.5k, 45k, 1.2M, 120M, 1.1B.
func tokens(v int64) string {
	switch {
	case v >= 999_500_000:
		return trim(fmt.Sprintf("%.1f", float64(v)/1e9)) + "B"
	case v >= 99_950_000:
		return strconv.FormatInt((v+500_000)/1_000_000, 10) + "M"
	case v >= 999_500:
		return trim(fmt.Sprintf("%.1f", float64(v)/1e6)) + "M"
	case v >= 1e4:
		return strconv.FormatInt((v+500)/1000, 10) + "k"
	case v >= 1e3:
		return trim(fmt.Sprintf("%.1f", float64(v)/1e3)) + "k"
	}
	return strconv.FormatInt(v, 10)
}

func trim(s string) string { return strings.TrimSuffix(s, ".0") }

func money(v float64) string {
	if v >= 100 {
		return strconv.FormatFloat(v, 'f', 0, 64)
	}
	return strconv.FormatFloat(v, 'f', 2, 64)
}

// Run is Main with the process's stdin, stdout and environment.
func Run(args []string) int { return Main(os.Stdin, os.Stdout, args, os.Getenv) }
