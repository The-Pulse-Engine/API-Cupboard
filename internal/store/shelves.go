package store

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

var (
	ErrBadUpstream = errors.New("upstream must be an https:// URL with a host and no user name or password")
	ErrBadInject   = errors.New("inject must be bearer, basic, header (with a valid header name) or query (with a query name)")
	ErrDuplicate   = errors.New("shelf name is used twice")
	ErrBadOrigin   = errors.New("allow_origins entries must look like http://localhost:3000: a scheme and a host, in lower case, with no path")

	// An HTTP header name is a token (RFC 9110, section 5.6.2).
	validHeader = regexp.MustCompile("^[!#$%&'*+.^_`|~0-9A-Za-z-]+$")

	// A query name is not a token, and checking it as one would not be enough:
	// "&", "#" and "+" are all valid token characters and all three change what a
	// raw query means. These are the characters that do - whitespace and "+" (form
	// decoding reads one as the other), "&" and "=" (separators), "#" (fragment),
	// "%" (an escape the name did not mean) and "?" - plus the control characters.
	// Everything else is written as it stands or escaped unambiguously.
	badQueryName = regexp.MustCompile("[\\s+&=#%?\\x00-\\x1f\\x7f]")
)

type Shelf struct {
	Name         string   `json:"name"`
	Upstream     string   `json:"upstream"`
	Inject       string   `json:"inject"`
	Header       string   `json:"header,omitempty"`
	Query        string   `json:"query,omitempty"`
	AllowOrigins []string `json:"allow_origins,omitempty"`
}

// Validate checks one shelf. Errors name the shelf, never a key.
func (s Shelf) Validate() error {
	if !ValidName(s.Name) {
		return fmt.Errorf("shelf %q: %w", s.Name, ErrBadName)
	}
	u, err := url.Parse(s.Upstream)
	// A user name or password in the URL would be a secret in a plaintext file.
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
		return fmt.Errorf("shelf %q: %w", s.Name, ErrBadUpstream)
	}
	// The proxy compares these to the browser's Origin header as plain strings.
	// "null" and "*" would let sandboxed pages from any site spend the key.
	for _, o := range s.AllowOrigins {
		u, err := url.Parse(o)
		if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Hostname() == "" || o != u.Scheme+"://"+strings.ToLower(u.Host) {
			return fmt.Errorf("shelf %q: %w", s.Name, ErrBadOrigin)
		}
	}
	switch {
	case s.Inject == "bearer", s.Inject == "basic",
		s.Inject == "header" && validHeader.MatchString(s.Header),
		s.Inject == "query" && s.Query != "" && !badQueryName.MatchString(s.Query):
		return nil
	}
	return fmt.Errorf("shelf %q: %w", s.Name, ErrBadInject)
}

func validateAll(shelves []Shelf) error {
	seen := map[string]bool{}
	for _, s := range shelves {
		if err := s.Validate(); err != nil {
			return err
		}
		if seen[s.Name] {
			return fmt.Errorf("shelf %q: %w", s.Name, ErrDuplicate)
		}
		seen[s.Name] = true
	}
	return nil
}

// ShelvesPath is %APPDATA%\api-cupboard\shelves.json on Windows and ~/.config/api-cupboard/shelves.json on Linux.
func ShelvesPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "api-cupboard", "shelves.json"), nil
}

// UILinkPath is the ui-link file next to shelves.json. cupboard serve writes the UI link
// with its session token there, and cupboard open reads it.
func UILinkPath() (string, error) {
	path, err := ShelvesPath()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(path), "ui-link"), nil
}

// TrimBOM removes the UTF-8 mark that some Windows editors and PowerShell put first. JSON does not allow it.
func TrimBOM(data []byte) []byte { return bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")) }

func LoadShelves(path string) ([]Shelf, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var shelves []Shelf
	if err := json.Unmarshal(TrimBOM(data), &shelves); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	// Files from v0 have no inject field.
	for i := range shelves {
		if shelves[i].Inject == "" {
			shelves[i].Inject = "bearer"
		}
	}
	// Users can edit this file by hand, and the proxy routes on it.
	if err := validateAll(shelves); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return shelves, nil
}

func SaveShelves(path string, shelves []Shelf) error {
	if err := validateAll(shelves); err != nil {
		return err
	}
	data, err := json.MarshalIndent(shelves, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	// Write a temp file of our own, flush it to disk, then rename it, so a
	// crash or a second writer never leaves a half-written shelves.json.
	f, err := os.CreateTemp(filepath.Dir(path), "shelves-*.tmp")
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = rename(f.Name(), path)
	}
	if err != nil {
		os.Remove(f.Name())
	}
	return err
}

// rename retries on Windows: while another process reads shelves.json (cupboard serve,
// cupboard list), replacing it fails with "Access is denied" for a moment.
func rename(from, to string) error {
	for try := 0; ; try++ {
		err := os.Rename(from, to)
		if err == nil || runtime.GOOS != "windows" || !errors.Is(err, fs.ErrPermission) || try == 100 {
			return err
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// A lock older than this belongs to a command that died. Real holders keep it for milliseconds,
// or for as long as a keychain password dialog stays open.
const staleLock = time.Minute

// LockShelves stops two cupboard commands from changing shelves.json at the
// same time. Take it before LoadShelves and hold it until SaveShelves returns.
func LockShelves(path string) (unlock func(), err error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	lock := path + ".lock"
	deadline := time.Now().Add(10 * time.Second)
	for {
		f, err := os.OpenFile(lock, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			f.Close()
			return func() { os.Remove(lock) }, nil
		}
		// Windows reports a lock file that is being deleted as a permission error.
		// Elsewhere, permission denied means the folder is read-only, and waiting will not help.
		busy := errors.Is(err, fs.ErrExist) || runtime.GOOS == "windows" && errors.Is(err, fs.ErrPermission)
		if !busy {
			return nil, fmt.Errorf("cannot lock shelves.json: %w", err)
		}
		// A command stopped while it held the lock (Ctrl+C, a crash) leaves it behind.
		// shortcut: two commands that find the same stale lock at once can both take it; fine for one person at a keyboard.
		if info, serr := os.Stat(lock); serr == nil && time.Since(info.ModTime()) > staleLock {
			os.Remove(lock)
			continue
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("another cupboard command holds %s; if none is running, wait a minute and try again", lock)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
