package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/The-Pulse-Engine/API-Cupboard/internal/store"
	"golang.org/x/term"
)

const addUsage = "usage: cupboard add <shelf> [--upstream URL] [--inject bearer|basic|header|query] [--header NAME] [--query NAME] [--stdin] [--force]"

func cmdAdd(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("add", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		fmt.Fprintln(stderr, addUsage)
		fs.PrintDefaults()
	}
	upstream := fs.String("upstream", "", "upstream URL, https only (asked if not set)")
	inject := fs.String("inject", "bearer", "how the proxy adds the key: bearer, basic, header or query")
	header := fs.String("header", "", "header name, for --inject header")
	query := fs.String("query", "", "query parameter name, for --inject query")
	fromStdin := fs.Bool("stdin", false, "read the key from stdin, for scripts")
	force := fs.Bool("force", false, "replace the shelf if it exists")

	// flag stops at the first non-flag argument, so parse again after the shelf name.
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() == 0 {
		fs.Usage()
		return 2
	}
	name := fs.Arg(0)
	if err := fs.Parse(fs.Args()[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() != 0 {
		fs.Usage()
		return 2
	}

	path, shelves, err := loadShelves()
	if err != nil {
		return fail(stderr, err)
	}
	// Check early so the user does not type a key for nothing. The check runs again under the lock.
	if findShelf(shelves, name) >= 0 && !*force {
		return fail(stderr, errExists(name))
	}

	// Without a console (Git Bash, for example) the key would show on screen, so stop before it is typed.
	// With --stdin on a console, the typed key would show too.
	fd, isConsole := consoleFd(stdin)
	if !*fromStdin && !isConsole {
		return fail(stderr, errNoConsole(name))
	}
	if *fromStdin && isConsole {
		return fail(stderr, errors.New("--stdin reads piped input: pipe the key in, or leave out --stdin to type it at a hidden prompt"))
	}

	in := bufio.NewReader(stdin)
	if *upstream == "" {
		if *fromStdin {
			return fail(stderr, errors.New("--stdin needs --upstream, because stdin holds the key"))
		}
		fmt.Fprint(stderr, "Upstream URL: ")
		if *upstream, err = readLine(in); err != nil {
			return fail(stderr, err)
		}
	}
	shelf := store.Shelf{Name: name, Upstream: *upstream, Inject: *inject, Header: *header, Query: *query}
	if err := shelf.Validate(); err != nil {
		return fail(stderr, err)
	}

	key, err := readKey(in, fd, *fromStdin, stderr)
	if err != nil {
		return fail(stderr, err)
	}
	// An empty key would mean "keep the old key" to PutShelf, but add always sets one.
	if key == "" {
		return fail(stderr, errors.New("the key is empty"))
	}
	// PutShelf reads shelves.json again under the lock: another command may have changed it while the user typed.
	err = store.PutShelf(path, shelf, key, *force)
	if errors.Is(err, store.ErrExists) {
		return fail(stderr, errExists(name))
	}
	if err != nil {
		return fail(stderr, err)
	}
	fmt.Fprintf(stdout, "added shelf %s\n", name)
	return 0
}

// readKey reads all of stdin, or prompts on the console without showing what is typed.
func readKey(in *bufio.Reader, fd int, all bool, stderr io.Writer) (string, error) {
	if all {
		data, err := io.ReadAll(in)
		return strings.TrimRight(string(data), "\r\n"), err
	}
	fmt.Fprint(stderr, "Key: ")
	data, err := term.ReadPassword(fd)
	fmt.Fprintln(stderr)
	return string(data), err
}

// consoleFd reports whether stdin or stderr is a console, and its file descriptor.
func consoleFd(stream any) (int, bool) {
	if f, ok := stream.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
		return int(f.Fd()), true
	}
	return 0, false
}

func readLine(in *bufio.Reader) (string, error) {
	line, err := in.ReadString('\n')
	if err == io.EOF && line != "" {
		err = nil
	}
	return strings.TrimRight(line, "\r\n"), err
}

func loadShelves() (string, []store.Shelf, error) {
	path, err := store.ShelvesPath()
	if err != nil {
		return "", nil, err
	}
	shelves, err := store.LoadShelves(path)
	return path, shelves, err
}

func findShelf(shelves []store.Shelf, name string) int {
	return slices.IndexFunc(shelves, func(s store.Shelf) bool { return s.Name == name })
}

func errExists(name string) error {
	return fmt.Errorf("shelf %q already exists, use --force to replace it", name)
}

func errNoShelf(name string) error {
	return fmt.Errorf("shelf %q does not exist, run cupboard list to see your shelves", name)
}

func errNoConsole(name string) error {
	msg := "cannot hide the key because stdin is not a console: use PowerShell or Windows Terminal, or pipe the key in with --stdin and --upstream"
	if os.Getenv("MSYSTEM") != "" {
		return fmt.Errorf("%s; in Git Bash, run: winpty cupboard add %s", msg, name)
	}
	return errors.New(msg)
}

func fail(stderr io.Writer, err error) int {
	fmt.Fprintf(stderr, "cupboard: %v\n", err)
	return 1
}

// shelfJSON is store.Shelf without omitempty, so scripts always find every field.
type shelfJSON struct {
	Name         string   `json:"name"`
	Upstream     string   `json:"upstream"`
	Inject       string   `json:"inject"`
	Header       string   `json:"header"`
	Query        string   `json:"query"`
	AllowOrigins []string `json:"allow_origins"`
}

func cmdList(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("list", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", false, "print shelves as JSON")
	fs.Usage = func() {
		fmt.Fprintln(stderr, "usage: cupboard list [--json]")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() != 0 {
		fs.Usage()
		return 2
	}
	_, shelves, err := loadShelves()
	if err != nil {
		return fail(stderr, err)
	}
	if *asJSON {
		out := make([]shelfJSON, 0, len(shelves))
		for _, s := range shelves {
			if s.AllowOrigins == nil {
				s.AllowOrigins = []string{}
			}
			out = append(out, shelfJSON(s))
		}
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(out); err != nil {
			return fail(stderr, err)
		}
		return 0
	}
	if len(shelves) == 0 {
		fmt.Fprintln(stdout, "No shelves yet. Run: cupboard add <shelf>")
		return 0
	}
	w := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "NAME\tUPSTREAM\tINJECT")
	for _, s := range shelves {
		rule := s.Inject
		if s.Inject == "header" {
			rule += " " + s.Header
		} else if s.Inject == "query" {
			rule += " " + s.Query
		}
		fmt.Fprintf(w, "%s\t%s\t%s\n", s.Name, s.Upstream, rule)
	}
	w.Flush()
	return 0
}

func cmdRemove(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 1 && (args[0] == "-h" || args[0] == "--help") {
		fmt.Fprintln(stderr, "usage: cupboard remove <shelf>")
		return 0
	}
	if len(args) != 1 {
		fmt.Fprintln(stderr, "usage: cupboard remove <shelf>")
		return 2
	}
	name := args[0]
	path, err := store.ShelvesPath()
	if err != nil {
		return fail(stderr, err)
	}
	err = store.RemoveShelf(path, name)
	if errors.Is(err, store.ErrNoShelf) {
		return fail(stderr, errNoShelf(name))
	}
	if err != nil {
		return fail(stderr, err)
	}
	fmt.Fprintf(stdout, "removed shelf %s\n", name)
	return 0
}

func cmdRename(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 1 && (args[0] == "-h" || args[0] == "--help") {
		fmt.Fprintln(stderr, "usage: cupboard rename <old> <new>")
		return 0
	}
	if len(args) != 2 {
		fmt.Fprintln(stderr, "usage: cupboard rename <old> <new>")
		return 2
	}
	oldName, newName := args[0], args[1]
	path, err := store.ShelvesPath()
	if err != nil {
		return fail(stderr, err)
	}
	// RenameShelf checks the names and both shelves under the lock.
	err = store.RenameShelf(path, oldName, newName)
	if errors.Is(err, store.ErrNoShelf) {
		return fail(stderr, errNoShelf(oldName))
	}
	if errors.Is(err, store.ErrExists) {
		// Not errExists: rename has no --force.
		return fail(stderr, fmt.Errorf("shelf %q already exists, choose another name", newName))
	}
	if err != nil {
		return fail(stderr, err)
	}
	fmt.Fprintf(stdout, "renamed shelf %s to %s\n", oldName, newName)
	fmt.Fprintf(stdout, "Note: cupboard.toml files that use %s are not changed. Update them to use %s.\n", oldName, newName)
	return 0
}
