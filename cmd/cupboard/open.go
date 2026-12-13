package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"path/filepath"

	"github.com/The-Pulse-Engine/API-Cupboard/internal/launcher"
	"github.com/The-Pulse-Engine/API-Cupboard/internal/store"
)

func cmdOpen(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	return runOpen(args, stderr, openUI, notifyOpenFailure)
}

func runOpen(args []string, stderr io.Writer, open func(int) error, notify func(string)) int {
	fs := flag.NewFlagSet("open", flag.ContinueOnError)
	fs.SetOutput(stderr)
	port := fs.Int("port", 9090, "port on 127.0.0.1")
	notifyOnFailure := fs.Bool("notify", false, "show a desktop notification if the UI fails to open")
	fs.Usage = func() {
		fmt.Fprintln(stderr, "usage: cupboard open [--notify] [--port N]")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() != 0 || *port < 1 || *port > 65535 {
		fmt.Fprintln(stderr, "usage: cupboard open [--notify] [--port N], with N from 1 to 65535")
		return 2
	}
	if err := open(*port); err != nil {
		status := fail(stderr, err)
		if *notifyOnFailure {
			notify(openFailureReason(err))
		}
		return status
	}
	return 0
}

func openUI(port int) error {
	linkPath, err := store.UILinkPath()
	if err != nil {
		return &openLinkPathError{err: err}
	}
	return launcher.Open(linkPath, port)
}

type openLinkPathError struct{ err error }

func (e *openLinkPathError) Error() string { return e.err.Error() }

func (e *openLinkPathError) Unwrap() error { return e.err }

func openFailureReason(err error) string {
	if reason := launcher.NotificationReason(err); reason != "" {
		return reason
	}
	if _, ok := err.(*openLinkPathError); ok {
		return "Could not locate the API Cupboard configuration. Run cupboard open in a terminal for details."
	}
	return openNotificationBody
}

const (
	openNotificationTitle = "API Cupboard"
	openNotificationBody  = "Could not open API Cupboard. Run 'cupboard open' in a terminal for details."
)

func cmdInstallShortcut(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 1 && (args[0] == "-h" || args[0] == "--help") {
		fmt.Fprintln(stderr, "usage: cupboard install-shortcut")
		return 0
	}
	if len(args) != 0 {
		fmt.Fprintln(stderr, "usage: cupboard install-shortcut")
		return 2
	}
	path, err := store.ShelvesPath()
	if err != nil {
		return fail(stderr, err)
	}
	made, err := launcher.InstallShortcut(filepath.Join(filepath.Dir(path), "cupboard.ico"))
	if err != nil {
		return fail(stderr, err)
	}
	fmt.Fprint(stdout, made)
	return 0
}
