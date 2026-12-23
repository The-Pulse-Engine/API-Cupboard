package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/The-Pulse-Engine/API-Cupboard/internal/proxy"
	"github.com/The-Pulse-Engine/API-Cupboard/internal/store"
	"github.com/zalando/go-keyring"
)

type doctorCheck struct {
	name   string
	ok     bool
	detail string
}

type shelvesFileState int

const (
	shelvesValid shelvesFileState = iota
	shelvesMissing
	shelvesUnreadable
	shelvesBadJSON
	shelvesInvalid
)

func cmdDoctor(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	fs.SetOutput(stderr)
	port := fs.Int("port", 9090, "proxy port to check on 127.0.0.1")
	fs.Usage = func() {
		fmt.Fprintln(stderr, "usage: cupboard doctor [--port N]")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() != 0 || *port < 1 || *port > 65535 {
		fmt.Fprintln(stderr, "usage: cupboard doctor [--port N], with N from 1 to 65535")
		return 2
	}
	return runDoctor(*port, stdout)
}

func runDoctor(port int, stdout io.Writer) int {
	keychain := checkKeychain()
	shelves, shelvesCheck, state := checkShelvesFile()
	checks := []doctorCheck{
		keychain,
		shelvesCheck,
		checkShelfKeys(keychain.ok, shelves, state),
		checkUpstreams(shelves, state),
		checkPort(port),
	}
	allOK := true
	for _, c := range checks {
		status := "OK"
		if !c.ok {
			status = "FAIL"
			allOK = false
		}
		fmt.Fprintf(stdout, "%-4s %s: %s\n", status, c.name, singleLine(c.detail))
	}
	if allOK {
		return 0
	}
	return 1
}

func checkKeychain() doctorCheck {
	// ReadKey never writes to the keychain and ignores any returned key value.
	_, err := store.ReadKey("cupboard-doctor-probe")
	if err == nil || errors.Is(err, keyring.ErrNotFound) {
		return doctorCheck{name: "keychain", ok: true, detail: "reachable"}
	}
	return doctorCheck{name: "keychain", ok: false, detail: err.Error()}
}

func checkShelvesFile() ([]store.Shelf, doctorCheck, shelvesFileState) {
	path, err := store.ShelvesPath()
	if err != nil {
		return nil, doctorCheck{name: "shelves", ok: false, detail: err.Error()}, shelvesUnreadable
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, doctorCheck{
			name:   "shelves",
			ok:     false,
			detail: fmt.Sprintf("%s does not exist; run: cupboard add <shelf>", path),
		}, shelvesMissing
	}
	if err != nil {
		return nil, doctorCheck{
			name:   "shelves",
			ok:     false,
			detail: fmt.Sprintf("cannot read %s: %v", path, err),
		}, shelvesUnreadable
	}
	var raw []store.Shelf
	if err := json.Unmarshal(store.TrimBOM(data), &raw); err != nil {
		return nil, doctorCheck{
			name:   "shelves",
			ok:     false,
			detail: fmt.Sprintf("%s is not valid JSON (%v); fix or remove %s", path, err, path),
		}, shelvesBadJSON
	}
	validated, err := store.LoadShelves(path)
	if err != nil {
		return raw, doctorCheck{
			name:   "shelves",
			ok:     false,
			detail: fmt.Sprintf("%v; fix %s", err, path),
		}, shelvesInvalid
	}
	return validated, doctorCheck{
		name:   "shelves",
		ok:     true,
		detail: fmt.Sprintf("%s (%s)", path, shelfCount(len(validated))),
	}, shelvesValid
}

func checkShelfKeys(keychainOK bool, shelves []store.Shelf, state shelvesFileState) doctorCheck {
	if !keychainOK {
		return doctorCheck{name: "keys", ok: false, detail: "cannot check shelf keys until the keychain is reachable"}
	}
	if state == shelvesUnreadable || state == shelvesBadJSON {
		return doctorCheck{name: "keys", ok: false, detail: "cannot check shelf keys until shelves.json is readable JSON"}
	}
	if state == shelvesMissing || len(shelves) == 0 {
		return doctorCheck{name: "keys", ok: true, detail: "no shelves to check"}
	}
	var missing []store.Shelf
	var badNames []string
	for _, s := range shelves {
		if !store.ValidName(s.Name) {
			badNames = append(badNames, s.Name)
			continue
		}
		_, err := store.ReadKey(s.Name)
		if errors.Is(err, keyring.ErrNotFound) {
			missing = append(missing, s)
			continue
		}
		if err != nil {
			return doctorCheck{name: "keys", ok: false, detail: err.Error()}
		}
	}
	if len(missing) > 0 {
		names := make([]string, len(missing))
		for i, s := range missing {
			names[i] = s.Name
		}
		return doctorCheck{
			name:   "keys",
			ok:     false,
			detail: fmt.Sprintf("missing key for %s; run: %s", strings.Join(names, ", "), proxy.AddCommand(missing[0])),
		}
	}
	if len(badNames) > 0 {
		return doctorCheck{
			name:   "keys",
			ok:     false,
			detail: fmt.Sprintf("invalid shelf name %s; fix shelves.json", strings.Join(badNames, ", ")),
		}
	}
	return doctorCheck{
		name:   "keys",
		ok:     true,
		detail: fmt.Sprintf("all %s have keys in the keychain", shelfCount(len(shelves))),
	}
}

func checkUpstreams(shelves []store.Shelf, state shelvesFileState) doctorCheck {
	if state == shelvesUnreadable || state == shelvesBadJSON {
		return doctorCheck{name: "upstreams", ok: false, detail: "cannot check upstreams until shelves.json is readable JSON"}
	}
	if state == shelvesMissing || len(shelves) == 0 {
		return doctorCheck{name: "upstreams", ok: true, detail: "no shelves to check"}
	}
	var bad []string
	for _, s := range shelves {
		u, err := url.Parse(s.Upstream)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
			bad = append(bad, s.Name)
		}
	}
	if len(bad) > 0 {
		return doctorCheck{
			name:   "upstreams",
			ok:     false,
			detail: fmt.Sprintf("non-https or invalid upstream for %s; set an https:// URL in shelves.json or the UI", strings.Join(bad, ", ")),
		}
	}
	return doctorCheck{
		name:   "upstreams",
		ok:     true,
		detail: fmt.Sprintf("all %s use https://", shelfCount(len(shelves))),
	}
}

var doctorHTTPClient = &http.Client{Timeout: 3 * time.Second}

func checkPort(port int) doctorCheck {
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	l, err := net.Listen("tcp", addr)
	if err == nil {
		l.Close()
		return doctorCheck{name: "port", ok: true, detail: fmt.Sprintf("%d is free", port)}
	}
	if isCupboardServe(port) {
		return doctorCheck{name: "port", ok: true, detail: fmt.Sprintf("%d has cupboard serve answering", port)}
	}
	return doctorCheck{
		name:   "port",
		ok:     false,
		detail: fmt.Sprintf("%d is in use by another program; stop it or run: cupboard serve --port <other>", port),
	}
}

// isCupboardServe probes the unauthenticated API endpoint; cupboard serve always
// answers 401 with a "cupboard:" prefix without needing a session token.
func isCupboardServe(port int) bool {
	resp, err := doctorHTTPClient.Get(fmt.Sprintf("http://127.0.0.1:%d/_ui/api/shelves", port))
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	return resp.StatusCode == http.StatusUnauthorized && bytes.HasPrefix(body, []byte("cupboard:"))
}

func shelfCount(n int) string {
	if n == 1 {
		return "1 shelf"
	}
	return fmt.Sprintf("%d shelves", n)
}

func singleLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}
