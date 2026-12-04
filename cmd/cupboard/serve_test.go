package main

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/The-Pulse-Engine/API-Cupboard/internal/store"
)

func TestServeUsage(t *testing.T) {
	for _, args := range [][]string{{"serve", "--port", "0"}, {"serve", "--port", "70000"}, {"serve", "extra"}} {
		if _, stderr, code := runCLI(t, "", args...); code != 2 || !strings.Contains(stderr, "usage") {
			t.Errorf("%v: code %d, stderr %q", args, code, stderr)
		}
	}
}

// The UI's Quit button must stop serve as Ctrl+C does. This runs on Windows too, unlike the signal tests.
func TestServeStopsOnQuit(t *testing.T) {
	setup(t)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	done := make(chan int, 1)
	go func() {
		done <- cli([]string{"serve", "--port", fmt.Sprint(port)}, strings.NewReader(""), io.Discard, io.Discard)
	}()

	page := fmt.Sprintf("http://127.0.0.1:%d", port)
	// serve writes the link after the port opens, so the link means that serve is ready.
	tok := ""
	for start := time.Now(); tok == ""; tok = uiToken(t) {
		if time.Since(start) > 5*time.Second {
			t.Fatal("serve did not write the UI link")
		}
		time.Sleep(20 * time.Millisecond)
	}
	req, _ := http.NewRequest("POST", page+"/_ui/api/quit", nil)
	req.Header.Set("Origin", page)
	req.Header.Set("X-Cupboard-Token", tok)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 204 {
		t.Fatalf("quit: status %d", resp.StatusCode)
	}
	select {
	case code := <-done:
		if code != 0 {
			t.Fatalf("code %d, want 0", code)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("serve did not stop after quit")
	}
}

// uiToken reads the token from the ui-link file that serve writes, or "" if there is none yet.
func uiToken(t *testing.T) string {
	t.Helper()
	path, err := store.ShelvesPath()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(filepath.Dir(path), "ui-link"))
	if err != nil {
		return ""
	}
	u, err := url.Parse(strings.TrimSpace(string(data)))
	if err != nil {
		t.Fatal(err)
	}
	return u.Query().Get("token")
}

func TestServePortInUse(t *testing.T) {
	setup(t)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	port := fmt.Sprint(l.Addr().(*net.TCPAddr).Port)
	_, stderr, code := runCLI(t, "", "serve", "--port", port)
	if code != 1 || !strings.Contains(stderr, "another cupboard serve") {
		t.Fatalf("code %d, stderr %q", code, stderr)
	}
	if tok := uiToken(t); tok != "" {
		t.Fatalf("a serve that did not start wrote a UI link with token %q", tok)
	}
}
