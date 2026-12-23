package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"runtime/debug"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

const usage = `usage: cupboard <command> [arguments]

commands:
  add <shelf>         save a key and its shelf settings
  completion <shell>  print a completion script for bash, zsh or powershell
  doctor              check the keychain, shelves file, keys and port
  install-shortcut    make a desktop and Start menu shortcut (Windows)
  list [--json]       show all shelves
  open                open the UI in the browser, start serve first if needed
  remove <shelf>      delete a shelf and its key
  rename <old> <new>  rename a shelf and move its key
  run -- <command>    start a command with the keys as env vars
  serve               start the local proxy

flags:
  --version           print the version
`

type command func(args []string, stdin io.Reader, stdout, stderr io.Writer) int

func main() {
	os.Exit(cli(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func cli(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("cupboard", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, usage) }
	showVersion := fs.Bool("version", false, "print the version")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if *showVersion {
		fmt.Fprintln(stdout, resolveVersion(version, moduleVersion()))
		return 0
	}
	commands := map[string]command{
		"add":              cmdAdd,
		"completion":       cmdCompletion,
		"doctor":           cmdDoctor,
		"install-shortcut": cmdInstallShortcut,
		"list":             cmdList,
		"open":             cmdOpen,
		"remove":           cmdRemove,
		"rename":           cmdRename,
		"run":              cmdRun,
		"serve":            cmdServe,
	}
	if fs.NArg() > 0 {
		if cmd, ok := commands[fs.Arg(0)]; ok {
			return cmd(fs.Args()[1:], stdin, stdout, stderr)
		}
	}
	fs.Usage()
	return 2
}

// resolveVersion returns the version to print. A version set at build time with
// -ldflags "-X main.version=..." wins; otherwise the version Go recorded for the
// main module is used, which is what "go install ...@version" stamps into the
// binary. With no recorded version, or "(devel)", it reports "dev".
func resolveVersion(buildTimeVersion, recordedVersion string) string {
	if buildTimeVersion != "" && buildTimeVersion != "dev" {
		return buildTimeVersion
	}
	if recordedVersion == "" || recordedVersion == "(devel)" {
		return "dev"
	}
	return recordedVersion
}

// moduleVersion reports the version Go recorded for the main module, or "" when
// the binary carries no build information.
func moduleVersion() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	return info.Main.Version
}
