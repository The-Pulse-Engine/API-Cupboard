package launcher

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/The-Pulse-Engine/API-Cupboard/internal/proxy"
	"github.com/The-Pulse-Engine/API-Cupboard/internal/reqlog"
	"github.com/The-Pulse-Engine/API-Cupboard/internal/ui"
)

// stub replaces startServe and browse for one test. It returns the links that Open
// opened and a counter of serve starts.
func stub(t *testing.T, serve func(port int) (<-chan struct{}, error)) (opened *[]string, starts *int) {
	t.Helper()
	opened, starts = new([]string), new(int)
	oldServe, oldBrowse := startServe, browse
	t.Cleanup(func() { startServe, browse = oldServe, oldBrowse })
	startServe = func(port int) (<-chan struct{}, error) {
		*starts++
		return serve(port)
	}
	browse = func(link string) error {
		*opened = append(*opened, link)
		return nil
	}
	return opened, starts
}

// cupboard runs the real UI handler on l, as cupboard serve does, and writes its link.
func cupboard(t *testing.T, l net.Listener, linkPath, token string) string {
	t.Helper()
	port := l.Addr().(*net.TCPAddr).Port
	h := ui.Handler(filepath.Join(t.TempDir(), "shelves.json"), token, func() {}, &reqlog.Log{}, http.NotFoundHandler())
	srv := proxy.NewServer(l, h)
	go srv.Serve(l)
	t.Cleanup(func() { srv.Close() })
	link := Link(port, token)
	// Error, not Fatal: TestOpenStartsServe calls this from another goroutine.
	if err := os.WriteFile(linkPath, []byte(link+"\n"), 0o600); err != nil {
		t.Error(err)
	}
	return link
}

func listen(t *testing.T) net.Listener {
	t.Helper()
	l, err := proxy.Listen(0)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func TestOpenRunningOnlyOpensBrowser(t *testing.T) {
	linkPath := filepath.Join(t.TempDir(), "ui-link")
	l := listen(t)
	link := cupboard(t, l, linkPath, "tok1")
	opened, starts := stub(t, func(int) (<-chan struct{}, error) { return nil, nil })
	if err := Open(linkPath, l.Addr().(*net.TCPAddr).Port); err != nil {
		t.Fatal(err)
	}
	if *starts != 0 || len(*opened) != 1 || (*opened)[0] != link {
		t.Fatalf("starts %d, opened %q, want only %q", *starts, *opened, link)
	}
}

// A cupboard runs, but ui-link holds the token of an earlier serve.
func TestOpenStaleLink(t *testing.T) {
	linkPath := filepath.Join(t.TempDir(), "ui-link")
	l := listen(t)
	port := l.Addr().(*net.TCPAddr).Port
	cupboard(t, l, linkPath, "new")
	os.WriteFile(linkPath, []byte(Link(port, "old")+"\n"), 0o600)
	opened, starts := stub(t, func(int) (<-chan struct{}, error) { return nil, nil })
	err := Open(linkPath, port)
	if got := NotificationReason(err); got != fmt.Sprintf("A cupboard serve runs on port %d, but its UI link is missing or invalid. Stop that serve and try again.", port) {
		t.Fatalf("desktop diagnostic = %q", got)
	}
	if err == nil || !strings.Contains(err.Error(), "holds no link") || *starts != 0 || len(*opened) != 0 {
		t.Fatalf("err %v, starts %d, opened %q", err, *starts, *opened)
	}
}

// Another program on the port must not get the token, a new serve or a browser tab.
func TestOpenForeignServer(t *testing.T) {
	for _, status := range []int{200, 401} {
		l := listen(t)
		port := l.Addr().(*net.TCPAddr).Port
		var sawToken atomic.Bool
		srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("X-Cupboard-Token") != "" {
				sawToken.Store(true)
			}
			http.Error(w, "not a cupboard", status)
		})}
		go srv.Serve(l)
		t.Cleanup(func() { srv.Close() })
		linkPath := filepath.Join(t.TempDir(), "ui-link")
		os.WriteFile(linkPath, []byte(Link(port, "secret")+"\n"), 0o600)
		opened, starts := stub(t, func(int) (<-chan struct{}, error) { return nil, nil })
		err := Open(linkPath, port)
		want := fmt.Sprintf("port %d is used by another program, not by cupboard serve", port)
		if got := NotificationReason(err); got != want {
			t.Fatalf("desktop diagnostic = %q, want %q", got, want)
		}
		if err == nil || !strings.Contains(err.Error(), "another program") || *starts != 0 || len(*opened) != 0 || sawToken.Load() {
			t.Fatalf("status %d: err %v, starts %d, opened %q, token sent %v", status, err, *starts, *opened, sawToken.Load())
		}
	}
}

func TestOpenStartsServe(t *testing.T) {
	linkPath := filepath.Join(t.TempDir(), "ui-link")
	l := listen(t)
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	os.WriteFile(linkPath, []byte(Link(port, "old")+"\n"), 0o600)
	links := make(chan string, 1)
	opened, starts := stub(t, func(p int) (<-chan struct{}, error) {
		if p != port {
			t.Errorf("serve on port %d, want %d", p, port)
		}
		go func() {
			time.Sleep(200 * time.Millisecond) // the launcher must wait for the new serve
			l, err := proxy.Listen(p)
			if err != nil {
				t.Error(err)
				links <- ""
				return
			}
			links <- cupboard(t, l, linkPath, "new")
		}()
		return make(chan struct{}), nil
	})
	if err := Open(linkPath, port); err != nil {
		t.Fatal(err)
	}
	if link := <-links; *starts != 1 || len(*opened) != 1 || (*opened)[0] != link {
		t.Fatalf("starts %d, opened %q, want %q", *starts, *opened, link)
	}
}

func TestOpenServeExits(t *testing.T) {
	l := listen(t)
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	opened, _ := stub(t, func(int) (<-chan struct{}, error) {
		exited := make(chan struct{})
		close(exited)
		return exited, nil
	})
	err := Open(filepath.Join(t.TempDir(), "ui-link"), port)
	want := fmt.Sprintf("cupboard serve stopped right after it started; run cupboard serve --port %d in a terminal to see why", port)
	if got := NotificationReason(err); got != want {
		t.Fatalf("desktop diagnostic = %q, want %q", got, want)
	}
	if err == nil || !strings.Contains(err.Error(), "stopped right after") || len(*opened) != 0 {
		t.Fatalf("err %v, opened %q", err, *opened)
	}
}

// When the browser cannot be opened, the error names the ui-link file and never the link.
func TestOpenBrowseErrorNamesLinkFile(t *testing.T) {
	linkPath := filepath.Join(t.TempDir(), "ui-link")
	l := listen(t)
	link := cupboard(t, l, linkPath, "tok1")
	oldBrowse := browse
	browse = func(string) error { return errors.New("no browser available: private-demo-detail") }
	t.Cleanup(func() { browse = oldBrowse })

	err := Open(linkPath, l.Addr().(*net.TCPAddr).Port)
	if err == nil {
		t.Fatal("want an error")
	}
	if got := NotificationReason(err); got != "Could not open the browser. Run cupboard open in a terminal for the link-file location." {
		t.Fatalf("desktop diagnostic = %q", got)
	}
	for _, want := range []string{"could not open the browser", "no browser available: private-demo-detail", linkPath} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("err %q does not contain %q", err, want)
		}
	}
	if strings.Contains(err.Error(), link) {
		t.Fatalf("err leaks the link: %v", err)
	}
}
