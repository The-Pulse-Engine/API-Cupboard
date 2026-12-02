package main

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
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
	for start := time.Now(); ; time.Sleep(20 * time.Millisecond) {
		req, _ := http.NewRequest("POST", page+"/_ui/api/quit", nil)
		req.Header.Set("Origin", page)
		resp, err := http.DefaultClient.Do(req)
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode != 204 {
				t.Fatalf("quit: status %d", resp.StatusCode)
			}
			break
		}
		if time.Since(start) > 5*time.Second {
			t.Fatalf("serve did not open the port: %v", err)
		}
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
}
