package reqlog

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func serve(h http.Handler, method, target string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, target, nil))
	return rec
}

func TestKeepsTheLastSizeNewestFirst(t *testing.T) {
	var l Log
	h := l.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	if got := l.Entries(); len(got) != 0 {
		t.Fatalf("empty log has %v", got)
	}
	for i := range Size + 50 {
		serve(h, "GET", fmt.Sprintf("/a/%d", i))
	}
	got := l.Entries()
	if len(got) != Size || got[0].Path != fmt.Sprintf("/a/%d", Size+49) || got[Size-1].Path != "/a/50" {
		t.Fatalf("%d entries, newest %q, oldest %q", len(got), got[0].Path, got[len(got)-1].Path)
	}
}

func TestEntryFields(t *testing.T) {
	var l Log
	h := l.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/openai/v1/x":
			w.WriteHeader(http.StatusContinue) // a 1xx is not the status
			w.WriteHeader(http.StatusTeapot)
		case "/stream/x":
			w.Write([]byte("data"))
			// The proxy flushes through http.ResponseController, which needs Unwrap.
			if err := http.NewResponseController(w).Flush(); err != nil {
				t.Errorf("flush: %v", err)
			}
		case "/gone/x":
			panic(http.ErrAbortHandler) // what the proxy does when the client leaves
		}
	}))
	serve(h, "POST", "/openai/v1/x?key=sk-secret")
	serve(h, "GET", "/stream/x")
	serve(h, "GET", "/%5Fui/x")
	serve(h, "GET", "/"+strings.Repeat("a", 2000))
	serve(h, strings.Repeat("M", 17), "/a/x")
	up := httptest.NewRequest("GET", "/ws/x", nil)
	up.Header.Set("Upgrade", "websocket") // the handler writes nothing, as when the proxy hijacks
	h.ServeHTTP(httptest.NewRecorder(), up)
	func() {
		defer func() { recover() }()
		serve(h, "GET", "/gone/x")
	}()

	got := l.Entries()
	want := []Entry{
		{Shelf: "gone", Method: "GET", Path: "/gone/x", Status: 200},
		{Shelf: "ws", Method: "GET", Path: "/ws/x", Status: 101},
		{Shelf: "a", Method: "OTHER", Path: "/a/x", Status: 200},
		{Shelf: "", Method: "GET", Path: "/" + strings.Repeat("a", 299) + "...", Status: 200},
		{Shelf: "", Method: "GET", Path: "/%5Fui/x", Status: 200},
		{Shelf: "stream", Method: "GET", Path: "/stream/x", Status: 200},
		{Shelf: "openai", Method: "POST", Path: "/openai/v1/x", Status: http.StatusTeapot},
	}
	if len(got) != len(want) {
		t.Fatalf("%d entries, want %d", len(got), len(want))
	}
	for i, w := range want {
		g := got[i]
		if g.Time.IsZero() || g.Shelf != w.Shelf || g.Method != w.Method || g.Path != w.Path || g.Status != w.Status {
			t.Errorf("entry %d = %+v, want %+v", i, g, w)
		}
	}
}

func TestClear(t *testing.T) {
	var l Log
	h := l.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	for i := range Size + 10 {
		serve(h, "GET", fmt.Sprintf("/a/%d", i))
	}
	l.Clear()
	if got := l.Entries(); len(got) != 0 {
		t.Fatalf("after Clear: %v", got)
	}
	// New entries start from empty again, not from the old ring position.
	serve(h, "GET", "/a/new")
	serve(h, "GET", "/a/newer")
	got := l.Entries()
	if len(got) != 2 || got[0].Path != "/a/newer" || got[1].Path != "/a/new" {
		t.Fatalf("after Clear and two requests: %+v", got)
	}
	l.Clear()
	l.Clear() // clearing an empty log is fine
	if got := l.Entries(); len(got) != 0 {
		t.Fatalf("after second Clear: %v", got)
	}
}

// Run with -race: the proxy serves many requests at once while the UI reads the log.
func TestConcurrentUse(t *testing.T) {
	var l Log
	h := l.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			for range 50 {
				serve(h, "GET", "/a/x")
				l.Entries()
			}
		})
	}
	wg.Wait()
	if got := len(l.Entries()); got != Size {
		t.Fatalf("%d entries, want %d", got, Size)
	}
}
