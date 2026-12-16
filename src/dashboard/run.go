package dashboard

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/artur-faizov/token-monitor/src/provider"
)

// Version can be overridden at build time: -ldflags "-X .../src/dashboard.Version=…"
var Version = "3.6.0"

const defaultPort = 8787

var (
	mainMu  sync.Mutex
	mainSrv *http.Server // the running server, for tests to shut down
	mainLn  net.Listener // its listener, for tests to read the bound port
)

// AppWindow, when set (the Windows app build), shows the dashboard in its own
// window instead of the browser. Run calls it on the calling goroutine once
// the server listens; it must return when the user closes the window or when
// stopped is closed (the server stopped, e.g. for an update), and Run then
// stops the server: one process, one window, closing it quits.
var AppWindow func(url string, stopped <-chan struct{})

var portTries = 20 // ports tried on "address already in use": PORT, PORT+1, …

// runningServer returns the server started by Run and its listener (nil until serving).
func runningServer() (*http.Server, net.Listener) {
	mainMu.Lock()
	defer mainMu.Unlock()
	return mainSrv, mainLn
}

// Run starts the dashboard serving the given providers merged into one view
// and returns the exit code. PROVIDER / --provider limit it to the named ones.
func Run(providers []provider.Provider, args []string) int {
	if slices.Contains(args, "--version") || slices.Contains(args, "-version") {
		fmt.Println(Version)
		return 0
	}
	dev := slices.Contains(args, "--dev") || slices.Contains(args, "-dev") || slices.Contains(args, "-dev=true") || slices.Contains(args, "--dev=true")

	providers, explicit, err := selectProviders(providers, args)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	// A provider named on the command line must have its data (unless it lets
	// the user pick a path in the page); without a filter, missing ones are
	// just left out of the merged view.
	if explicit {
		for _, p := range providers {
			if err := p.Available(); err != nil && p.FatalWhenMissing() {
				fmt.Fprintf(os.Stderr, "%s data not found: %v\n", p.Name(), err)
				return 1
			}
		}
	}

	port := defaultPort
	if p := os.Getenv("PORT"); p != "" {
		if v, err := strconv.Atoi(p); err == nil {
			port = v
		}
	}

	var ln net.Listener
	for off := 0; off < portTries; off++ {
		p := port + off
		l, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(p))
		if err == nil {
			ln = l
			if off > 0 {
				fmt.Printf("Port %d already in use — using %d instead.\n", port, p)
			}
			break
		}
		if off == portTries-1 {
			fmt.Printf("Cannot start server on port %d: %v\n", p, err)
			fmt.Printf("Try a different port:  PORT=%d go run ./cmd/dashboard\n", p+1)
			return 1
		}
	}
	port = ln.Addr().(*net.TCPAddr).Port

	url := fmt.Sprintf("http://localhost:%d", port)
	fmt.Printf("Token usage tree: %s  (read-only)\n", url)
	for _, p := range providers {
		if p.Available() == nil {
			fmt.Printf("  %s: %s\n", p.Name(), p.DataPath())
		} else if p.PathSwitchable() && p.DataPath() != "" {
			fmt.Printf("  %s: data not found: %s — pick it in Settings → data sources\n", p.Name(), p.DataPath())
		}
	}

	if os.Getenv("NO_BROWSER") == "" && AppWindow == nil {
		time.AfterFunc(500*time.Millisecond, func() { openBrowser(url) })
	}

	handler := newServer(dev, providers)
	handler.prices.path = defaultPricesPath()
	handler.settings.path = defaultSettingsPath()
	handler.linksPath = sessionLinksPath(handler.settings.path)
	handler.tasksPath = sessionTasksPath(handler.settings.path)
	go handler.warmTree()
	srv := &http.Server{Handler: handler}
	mainMu.Lock()
	mainSrv, mainLn = srv, ln
	mainMu.Unlock()
	done := make(chan os.Signal, 1)
	signal.Notify(done, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-done
		srv.Shutdown(context.Background())
	}()
	var serveErr error
	if AppWindow == nil {
		serveErr = srv.Serve(ln)
	} else {
		errc := make(chan error, 1)
		stopped := make(chan struct{})
		go func() { errc <- srv.Serve(ln); close(stopped) }()
		AppWindow(url, stopped)
		srv.Shutdown(context.Background())
		serveErr = <-errc
	}
	if err := serveErr; err != nil && err != http.ErrServerClosed {
		fmt.Fprintf(os.Stderr, "server error: %v\n", err)
		return 1
	}
	if restart := pendingRestart(); restart != nil {
		fmt.Println("\nrestarting with the update…")
		restart() // does not return
	}
	fmt.Println("\nbye")
	return 0
}
