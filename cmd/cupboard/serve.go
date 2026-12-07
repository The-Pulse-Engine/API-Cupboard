package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/The-Pulse-Engine/API-Cupboard/internal/launcher"
	"github.com/The-Pulse-Engine/API-Cupboard/internal/proxy"
	"github.com/The-Pulse-Engine/API-Cupboard/internal/reqlog"
	"github.com/The-Pulse-Engine/API-Cupboard/internal/store"
	"github.com/The-Pulse-Engine/API-Cupboard/internal/ui"
)

func cmdServe(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.SetOutput(stderr)
	port := fs.Int("port", 9090, "port on 127.0.0.1")
	fs.Usage = func() {
		fmt.Fprintln(stderr, "usage: cupboard serve [--port N]")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
				if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() != 0 || *port < 1 || *port > 65535 {
		fmt.Fprintln(stderr, "usage: cupboard serve [--port N], with N from 1 to 65535")
		return 2
	}

	path, err := store.ShelvesPath()
	if err != nil {
		return fail(stderr, err)
	}
	load := func() ([]store.Shelf, error) { return store.LoadShelves(path) }

	// Register before the port opens, so a stop signal that comes right after cannot kill us mid-start.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, quit := context.WithCancel(ctx) // the UI's Quit button stops us like Ctrl+C
	defer quit()
	l, err := proxy.Listen(*port)
	if err != nil {
		return fail(stderr, err)
	}
	// A new session token on each start (security requirement 5). Write the link only after the
	// port opened, so a second serve that fails on a busy port keeps the running one's link.
	b := make([]byte, 32)
	rand.Read(b) // never fails since Go 1.24
	token := hex.EncodeToString(b)
	link := launcher.Link(*port, token)
	linkPath, err := store.UILinkPath()
	if err == nil {
		os.Remove(linkPath) // WriteFile sets 0600 only on a new file
		err = os.MkdirAll(filepath.Dir(linkPath), 0o700)
	}
	if err == nil {
		err = os.WriteFile(linkPath, []byte(link+"\n"), 0o600)
	}
	if err != nil {
		l.Close()
		return fail(stderr, err)
	}
	srv := proxy.NewServer(l, ui.Handler(path, token, quit, &reqlog.Log{}, proxy.Handler(load, store.ReadKey, nil)))
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(l) }()
	fmt.Fprintf(stdout, "cupboard: proxy on http://127.0.0.1:%d, press Ctrl+C to stop\n", *port)
	// Print the link only on a console: redirected output can end up in a log file.
	if _, ok := consoleFd(stdout); ok {
		fmt.Fprintf(stdout, "cupboard: open the UI at %s\n", link)
	} else {
		fmt.Fprintf(stdout, "cupboard: the UI link is in %s\n", linkPath)
	}

	select {
	case err := <-errc:
		return fail(stderr, err)
	case <-ctx.Done():
	}
	stop() // from here, a second Ctrl+C ends the process at once

	// Give open requests a few seconds to finish, then close the rest (an open stream, for example).
	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownWait)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); errors.Is(err, context.DeadlineExceeded) {
		srv.Close()
		fmt.Fprintln(stdout, "cupboard: closed requests that were still open")
	} else if err != nil {
		return fail(stderr, err)
	}
	fmt.Fprintln(stdout, "cupboard: proxy stopped")
	return 0
}

// shutdownWait is how long open requests get to finish. Tests make it short.
var shutdownWait = 5 * time.Second
