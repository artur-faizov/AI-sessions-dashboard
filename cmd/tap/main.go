// Command tap debugs prefix capture (docs/prefix-capture.md).
//
// Listener mode (default): a record-only fake model API on 127.0.0.1. The
// first stdout line is its base URL; point a tool at it. Every request is
// saved to -out (credential headers masked) and answered with a
// non-retryable 400. It stops after the first request with tools[] (unless
// -keep) or after -timeout, and prints how that request splits into items.
//
// opencode mode (-opencode <provider>/<model>): runs the dashboard's capture
// run in the current folder (or -dir) and prints the items. Nothing is
// stored and the user's opencode config and DB are not touched.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/artur-faizov/token-monitor/src/provider"
	"github.com/artur-faizov/token-monitor/src/provider/capture"
	"github.com/artur-faizov/token-monitor/src/provider/opencode"
)

func main() {
	out := flag.String("out", filepath.Join(os.TempDir(), "tap-capture"), "listener mode: directory for the recorded requests")
	timeout := flag.Duration("timeout", 60*time.Second, "listener mode: give up after this long")
	keep := flag.Bool("keep", false, "listener mode: keep recording after the first tools[] request (until -timeout)")
	oc := flag.String("opencode", "", "run opencode with this <provider>/<model> and print its prefix")
	dir := flag.String("dir", ".", "opencode mode: the folder to run in")
	flag.Parse()

	if *oc != "" {
		prov, model, ok := strings.Cut(*oc, "/")
		if !ok {
			fatal(fmt.Errorf("-opencode wants <provider>/<model>"))
		}
		start := time.Now()
		c, err := opencode.RunCapture(*dir, prov, model)
		if err != nil {
			fatal(err)
		}
		fmt.Fprintf(os.Stderr, "tap: opencode %s, %s, %s in %s\n", c.Version, c.Format, *oc, time.Since(start).Round(time.Millisecond))
		printItems(c.Items)
		return
	}

	ln, err := capture.Listen(*out)
	if err != nil {
		fatal(err)
	}
	defer ln.Close()
	// first stdout line is the base URL, so a caller can read it and start the client
	fmt.Println(ln.URL())

	deadline := time.After(*timeout)
	if *keep {
		<-deadline
		fmt.Fprintf(os.Stderr, "tap: done, %d requests recorded\n", len(ln.Requests()))
		return
	}
	select {
	case req := <-ln.Tools():
		time.Sleep(300 * time.Millisecond) // let the response flush
		format, items, err := capture.Parse(req.Path, req.Body, capture.Options{})
		if err != nil {
			fatal(err)
		}
		fmt.Fprintf(os.Stderr, "tap: captured %s %s (%s)\n", req.Method, req.Path, format)
		printItems(items)
	case <-deadline:
		fmt.Fprintln(os.Stderr, "tap: timeout, no request with tools[]")
		os.Exit(2)
	}
}

// printItems lists the items, one per line, and their token sum.
func printItems(items []provider.ContextItem) {
	for _, it := range items {
		fmt.Printf("%-13s %7d  %s\n", it.Kind, it.Tokens, it.Label)
	}
	fmt.Printf("%-13s %7d\n", "total", provider.SumTokens(items))
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "tap:", err)
	os.Exit(1)
}
