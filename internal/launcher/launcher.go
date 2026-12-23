// Package launcher opens the cupboard UI in the browser. It starts cupboard serve first
// if no cupboard runs on the port. The desktop shortcut runs it as cupboard open.
package launcher

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// openError keeps the terminal detail separate from the desktop diagnostic.
type openError struct {
	err    error
	reason string
}

func (e *openError) Error() string { return e.err.Error() }

func (e *openError) Unwrap() error { return e.err }

// NotificationReason returns only an explicitly curated reason. In particular,
// never derive desktop text from an arbitrary error or an OS/HTTP cause.
func NotificationReason(err error) string {
	if e, ok := err.(*openError); ok {
		return e.reason
	}
	return ""
}

// Open opens the UI of the cupboard on port in the browser. If nothing listens on the
// port, it first starts cupboard serve in the background and waits until it answers.
// linkPath is the ui-link file that cupboard serve writes.
func Open(linkPath string, port int) error {
	link, err := probe(linkPath, port)
	if errors.Is(err, errStaleLink) {
		return &openError{
			err:    fmt.Errorf("a cupboard serve runs on port %d, but %s holds no link for it; stop that serve and run cupboard open again", port, linkPath),
			reason: fmt.Sprintf("A cupboard serve runs on port %d, but its UI link is missing or invalid. Stop that serve and try again.", port),
		}
	}
	if errors.Is(err, errNotRunning) {
		link, err = start(linkPath, port)
	}
	if err != nil {
		return err
	}
	if err := browse(link); err != nil {
		return &openError{
			err:    fmt.Errorf("could not open the browser (%v); open the link in %s by hand", err, linkPath),
			reason: "Could not open the browser. Run cupboard open in a terminal for the link-file location.",
		}
	}
	return nil
}

// Link is the UI link with the session token. cupboard serve writes it to ui-link,
// and Open reads it back, so both must use this one format.
func Link(port int, token string) string {
	return fmt.Sprintf("http://127.0.0.1:%d/?token=%s", port, token)
}

var (
	errNotRunning = errors.New("nothing listens on the port")
	errStaleLink  = errors.New("the ui-link file holds no valid link for this cupboard")
	client        = &http.Client{Timeout: 3 * time.Second}
)

// probe returns the UI link if a cupboard answers on port and accepts the token in linkPath.
// It sends the token only after the server showed that it is a cupboard, so another
// program on the port never sees the token.
func probe(linkPath string, port int) (string, error) {
	base := fmt.Sprintf("http://127.0.0.1:%d", port)
	status, body, err := get(base+"/_ui/api/shelves", "")
	if err != nil {
		var op *net.OpError
		if errors.As(err, &op) && op.Op == "dial" {
			return "", errNotRunning
		}
		reason := fmt.Sprintf("port %d is used by another program, not by cupboard serve", port)
		return "", &openError{err: fmt.Errorf("%s: %w", reason, err), reason: reason}
	}
	// Without the token, every cupboard API route answers 401 with a "cupboard:" message.
	if status != http.StatusUnauthorized || !bytes.HasPrefix(body, []byte("cupboard:")) {
		detail := fmt.Errorf("port %d is used by another program, not by cupboard serve", port)
		return "", &openError{err: detail, reason: detail.Error()}
	}
	data, _ := os.ReadFile(linkPath)
	link := strings.TrimSpace(string(data))
	token, ok := strings.CutPrefix(link, Link(port, ""))
	if !ok || token == "" {
		return "", errStaleLink
	}
	if status, _, err = get(base+"/_ui/api/shelves", token); err != nil {
		return "", &openError{err: err, reason: fmt.Sprintf("Could not complete the UI check on port %d. Run cupboard open in a terminal for details.", port)}
	}
	if status != http.StatusOK {
		return "", errStaleLink // an old link from an earlier cupboard serve
	}
	return link, nil
}

func get(url, token string) (int, []byte, error) {
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return 0, nil, err
	}
	if token != "" {
		req.Header.Set("X-Cupboard-Token", token)
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	return resp.StatusCode, body, nil
}

// startTimeout is how long Open waits for a new cupboard serve to answer.
var startTimeout = 15 * time.Second

// start starts cupboard serve and waits until it answers and has written its link.
func start(linkPath string, port int) (string, error) {
	exited, err := startServe(port)
	if err != nil {
		return "", &openError{err: err, reason: fmt.Sprintf("Could not start cupboard serve on port %d. Run cupboard open in a terminal for details.", port)}
	}
	deadline := time.Now().Add(startTimeout)
	for {
		link, err := probe(linkPath, port)
		if err == nil {
			return link, nil
		}
		if !errors.Is(err, errNotRunning) && !errors.Is(err, errStaleLink) {
			return "", err
		}
		select {
		case <-exited:
			// After two quick clicks, this serve can stop on the busy port while the other one starts.
			if link, err := probe(linkPath, port); err == nil {
				return link, nil
			}
			detail := fmt.Errorf("cupboard serve stopped right after it started; run cupboard serve --port %d in a terminal to see why", port)
			return "", &openError{err: detail, reason: detail.Error()}
		case <-time.After(100 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			detail := fmt.Errorf("cupboard serve did not answer on port %d within %v; run cupboard serve --port %d in a terminal to see why", port, startTimeout, port)
			return "", &openError{err: detail, reason: detail.Error()}
		}
	}
}

// startServe starts this binary as cupboard serve, detached from the terminal. The
// channel closes when that process ends. Tests replace it.
var startServe = func(port int) (<-chan struct{}, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(exe, "serve", "--port", strconv.Itoa(port))
	cmd.SysProcAttr = detached
	cmd.Dir = filepath.Dir(exe) // Windows locks the folder that a process runs in, so do not hold the user's project
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	exited := make(chan struct{})
	go func() {
		cmd.Wait()
		close(exited)
	}()
	return exited, nil
}

// browse opens link in the default browser. Tests replace it.
var browse = func(link string) error {
	return startBrowser(browserCommand(link))
}

// startBrowser starts cmd and reports a failure that comes soon, for example xdg-open with no
// browser installed. Some browsers keep the command running, so it does not wait for the end.
func startBrowser(cmd *exec.Cmd) error {
	if err := cmd.Start(); err != nil {
		return err
	}
	if runtime.GOOS == "windows" {
		return nil // rundll32 does not report failures in its exit code
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		return err
	case <-time.After(browserWait):
		return nil
	}
}

// browserWait is how long startBrowser waits for an error. Tests make it short.
var browserWait = 3 * time.Second
