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
	fs := flag.NewFlagSet("open", flag.ContinueOnError)
	fs.SetOutput(stderr)
	port := fs.Int("port", 9090, "port on 127.0.0.1")
	fs.Usage = func() {
		fmt.Fprintln(stderr, "usage: cupboard open [--port N]")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() != 0 || *port < 1 || *port > 65535 {
		fmt.Fprintln(stderr, "usage: cupboard open [--port N], with N from 1 to 65535")
		return 2
	}
	linkPath, err := store.UILinkPath()
	if err != nil {
		return fail(stderr, err)
	}
	if err := launcher.Open(linkPath, *port); err != nil {
		return fail(stderr, err)
	}
	return 0
}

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
