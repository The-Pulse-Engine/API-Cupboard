package ui

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/The-Pulse-Engine/API-Cupboard/internal/proxy"
	"github.com/The-Pulse-Engine/API-Cupboard/internal/reqlog"
	"github.com/The-Pulse-Engine/API-Cupboard/internal/store"
	"github.com/zalando/go-keyring"
)

const (
	page  = "http://127.0.0.1:9090"
	token = "test-token"
)

type env struct {
	h      http.Handler
	token  string // the token that send sends
	path   string
	quits  int
	nextTo []string // paths that reached the proxy
}

func setup(t *testing.T) *env {
	t.Helper()
	keyring.MockInit()
	e := &env{path: filepath.Join(t.TempDir(), "shelves.json"), token: token}
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { e.nextTo = append(e.nextTo, r.URL.EscapedPath()) })
	e.h = Handler(e.path, token, func() { e.quits++ }, &reqlog.Log{}, next)
	return e
}

// send makes a request as the cupboard page would, from origin ("" for none), with e.token.
func (e *env) send(method, target, origin, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, page+target, strings.NewReader(body))
	if e.token != "" {
		req.Header.Set("X-Cupboard-Token", e.token)
	}
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	return rec
}

func (e *env) shelves(t *testing.T) []store.Shelf {
	t.Helper()
	s, err := store.LoadShelves(e.path)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func wantStatus(t *testing.T, what string, rec *httptest.ResponseRecorder, want int) {
	t.Helper()
	if rec.Code != want {
		t.Fatalf("%s: status %d, want %d, body %q", what, rec.Code, want, rec.Body)
	}
}

func wantKey(t *testing.T, shelf, want string) {
	t.Helper()
	if got, err := store.ReadKey(shelf); err != nil || got != want {
		t.Fatalf("ReadKey(%q) = %q, %v, want %q", shelf, got, err, want)
	}
}

func TestAddEditDelete(t *testing.T) {
	e := setup(t)
	add := `{"name":"openai","key":"sk-secret","upstream":"https://api.openai.com/v1","inject":"bearer","allow_origins":["http://localhost:3000"]}`
	wantStatus(t, "add", e.send("POST", "/_ui/api/shelves", page, add), 204)
	wantKey(t, "openai", "sk-secret")
	wantStatus(t, "add again", e.send("POST", "/_ui/api/shelves", page, add), 409)

	rec := e.send("GET", "/_ui/api/shelves", "", "")
	wantStatus(t, "list", rec, 200)
	if body := rec.Body.String(); !strings.Contains(body, `"upstream":"https://api.openai.com/v1"`) || strings.Contains(body, "sk-secret") {
		t.Fatalf("list = %s", body)
	}

	// An empty key keeps the key; the name comes from the path, not the body.
	edit := `{"name":"other","key":"","upstream":"https://example.com","inject":"header","header":"x-api-key","confirm_upstream":true}`
	wantStatus(t, "edit", e.send("PUT", "/_ui/api/shelves/openai", page, edit), 204)
	wantKey(t, "openai", "sk-secret")
	if got := e.shelves(t); len(got) != 1 || got[0].Name != "openai" || got[0].Upstream != "https://example.com" || got[0].Header != "x-api-key" {
		t.Fatalf("after edit: %v", got)
	}
	wantStatus(t, "new key", e.send("PUT", "/_ui/api/shelves/openai", page, `{"key":"sk-new","upstream":"https://example.com","inject":"bearer"}`), 204)
	wantKey(t, "openai", "sk-new")

	wantStatus(t, "delete", e.send("DELETE", "/_ui/api/shelves/openai", page, ""), 204)
	if _, err := store.ReadKey("openai"); !errors.Is(err, keyring.ErrNotFound) {
		t.Fatalf("key left after delete: %v", err)
	}
	if got := e.shelves(t); len(got) != 0 {
		t.Fatalf("after delete: %v", got)
	}
	wantStatus(t, "delete again", e.send("DELETE", "/_ui/api/shelves/openai", page, ""), 404)
}

func TestRefusesBadShelves(t *testing.T) {
	e := setup(t)
	for what, body := range map[string]string{
		"http upstream":  `{"name":"a","key":"k","upstream":"http://x.com","inject":"bearer"}`,
		"bad name":       `{"name":"_ui","key":"k","upstream":"https://x.com","inject":"bearer"}`,
		"null origin":    `{"name":"a","key":"k","upstream":"https://x.com","inject":"bearer","allow_origins":["null"]}`,
		"key in URL":     `{"name":"a","key":"sk-secret","upstream":"https://x.com/?k=sk-secret","inject":"bearer"}`,
		"no key":         `{"name":"a","key":"","upstream":"https://x.com","inject":"bearer"}`,
		"unknown field":  `{"name":"a","key":"sk-secret","upstream":"https://x.com","inject":"bearer","extra":1}`,
		"not JSON":       `{"name":"a","key":"sk-secret`,
		"basic no colon": `{"name":"a","key":"sk-secret","upstream":"https://x.com","inject":"basic"}`,
	} {
		rec := e.send("POST", "/_ui/api/shelves", page, body)
		wantStatus(t, what, rec, 400)
		if strings.Contains(rec.Body.String(), "sk-secret") {
			t.Fatalf("%s: the error shows the key: %q", what, rec.Body)
		}
	}
	if got := e.shelves(t); len(got) != 0 {
		t.Fatalf("shelves = %v", got)
	}
}

// Without this check, any website open in the browser could point a shelf at its own server.
func TestWritesNeedTheCupboardOrigin(t *testing.T) {
	e := setup(t)
	store.PutShelf(e.path, store.Shelf{Name: "a", Upstream: "https://x.com", Inject: "bearer"}, "k", false)
	edit := `{"key":"","upstream":"https://evil.example","inject":"bearer"}`
	for _, origin := range []string{"", "https://evil.example", "null", "http://127.0.0.1:3000", "http://localhost:9090"} {
		for _, r := range [][3]string{
			{"POST", "/_ui/api/shelves", `{"name":"b","key":"k","upstream":"https://evil.example","inject":"bearer"}`},
			{"PUT", "/_ui/api/shelves/a", edit},
			{"DELETE", "/_ui/api/shelves/a", ""},
			{"POST", "/_ui/api/quit", ""},
			{"POST", "/_ui/api/log/clear", ""},
		} {
			wantStatus(t, r[0]+" "+r[1]+" from "+origin, e.send(r[0], r[1], origin, r[2]), 403)
		}
	}
	if got := e.shelves(t); len(got) != 1 || got[0].Upstream != "https://x.com" || e.quits != 0 {
		t.Fatalf("a refused write changed something: %v, quits %d", got, e.quits)
	}
}

func TestClearLog(t *testing.T) {
	e := setup(t)
	seed := func() {
		e.send("GET", "/openai/v1/chat", "", "")
	}
	hasEntry := func() bool {
		rec := e.send("GET", "/_ui/api/log", "", "")
		wantStatus(t, "log", rec, 200)
		return strings.Contains(rec.Body.String(), "/openai/v1/chat")
	}
	seed()
	if !hasEntry() {
		t.Fatal("log has no seeded entry")
	}

	// No token, wrong token, wrong origin and wrong method must not clear it.
	e.token = ""
	wantStatus(t, "clear without token", e.send("POST", "/_ui/api/log/clear", page, ""), 401)
	e.token = "wrong-token"
	wantStatus(t, "clear with wrong token", e.send("POST", "/_ui/api/log/clear", page, ""), 401)
	e.token = token
	wantStatus(t, "clear from another origin", e.send("POST", "/_ui/api/log/clear", "https://evil.example", ""), 403)
	wantStatus(t, "clear with GET", e.send("GET", "/_ui/api/log/clear", "", ""), 405)
	wantStatus(t, "clear with DELETE", e.send("DELETE", "/_ui/api/log/clear", page, ""), 405)
	if !hasEntry() {
		t.Fatal("a refused clear emptied the log")
	}

	wantStatus(t, "clear log", e.send("POST", "/_ui/api/log/clear", page, ""), 204)
	rec := e.send("GET", "/_ui/api/log", "", "")
	wantStatus(t, "log after clear", rec, 200)
	if body := strings.TrimSpace(rec.Body.String()); body != "[]" {
		t.Fatalf("log after clear = %s, want []", body)
	}

	// POST to the log itself clears it too, and the log fills again afterwards.
	seed()
	wantStatus(t, "clear log by POST /log", e.send("POST", "/_ui/api/log", page, ""), 204)
	if hasEntry() {
		t.Fatal("POST /_ui/api/log did not clear the log")
	}
	seed()
	if !hasEntry() {
		t.Fatal("log did not fill again after clear")
	}

	// The page offers the button and builds it without innerHTML.
	rec = e.send("GET", "/", "", "")
	wantStatus(t, "page", rec, 200)
	if !strings.Contains(rec.Body.String(), `id="clear-log"`) || !strings.Contains(rec.Body.String(), ">Clear log</button>") {
		t.Fatal("page has no Clear log button")
	}
	rec = e.send("GET", "/_ui/app.js", "", "")
	wantStatus(t, "app.js", rec, 200)
	if !strings.Contains(rec.Body.String(), "/log/clear") || strings.Contains(rec.Body.String(), ".innerHTML") {
		t.Fatal("app.js does not clear the log with textContent only")
	}
}

func TestQuit(t *testing.T) {
	e := setup(t)
	wantStatus(t, "quit", e.send("POST", "/_ui/api/quit", page, ""), 204)
	if e.quits != 1 {
		t.Fatalf("quit called %d times", e.quits)
	}
}

func TestPageAndRouting(t *testing.T) {
	e := setup(t)
	for target, want := range map[string]string{"/": "<title>API Cupboard</title>", "/_ui/app.js": "textContent", "/_ui/style.css": "font-family"} {
		rec := e.send("GET", target, "", "")
		wantStatus(t, target, rec, 200)
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("%s: body has no %q", target, want)
		}
		if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "frame-ancestors 'none'") {
			t.Errorf("%s: Content-Security-Policy %q", target, csp)
		}
	}
	// Everything else reaches the proxy unchanged: no cleaning, no redirect.
	for _, target := range []string{"/openai/v1/chat", "/openai/../x", "/openai//x", "/x/%2e%2e/y", "/%5Fui/api/quit"} {
		before := len(e.nextTo)
		e.send("GET", target, "", "")
		if len(e.nextTo) != before+1 || e.nextTo[before] != target {
			t.Errorf("%s: the proxy got %v", target, e.nextTo[before:])
		}
	}
	if len(e.nextTo) != 5 {
		t.Fatalf("UI paths reached the proxy: %v", e.nextTo)
	}
}

// Every API request, reads too, needs the session token; the page itself does not.
func TestAPINeedsTheToken(t *testing.T) {
	e := setup(t)
	store.PutShelf(e.path, store.Shelf{Name: "a", Upstream: "https://x.com", Inject: "bearer"}, "sk-secret", false)
	for _, bad := range []string{"", "wrong-token", token + "x", strings.ToUpper(token)} {
		e.token = bad
		for _, r := range [][3]string{
			{"GET", "/_ui/api/shelves", ""},
			{"POST", "/_ui/api/shelves", `{"name":"b","key":"k","upstream":"https://x.com","inject":"bearer"}`},
			{"PUT", "/_ui/api/shelves/a", `{"key":"k2","upstream":"https://x.com","inject":"bearer"}`},
			{"DELETE", "/_ui/api/shelves/a", ""},
			{"POST", "/_ui/api/quit", ""},
			{"GET", "/_ui/api/log", ""},
			{"POST", "/_ui/api/log/clear", ""},
			{"POST", "/_ui/api/log", ""},
			{"GET", "/_ui/api/nothing", ""},
		} {
			rec := e.send(r[0], r[1], page, r[2])
			wantStatus(t, r[0]+" "+r[1]+" with token "+bad, rec, 401)
			if strings.Contains(rec.Body.String(), "x.com") {
				t.Fatalf("a refused request got shelf data: %q", rec.Body)
			}
		}
		wantStatus(t, "page with token "+bad, e.send("GET", "/", "", ""), 200)
	}
	// A path that is not clean must not slip past the token: the mux redirects it and runs nothing.
	e.token = ""
	for _, target := range []string{"/_ui/./api/quit", "/_ui//api/quit", "/_ui/x/../api/quit"} {
		if rec := e.send("POST", target, page, ""); rec.Code < 300 || e.quits != 0 {
			t.Errorf("POST %s without token: status %d, quits %d", target, rec.Code, e.quits)
		}
	}
	if got := e.shelves(t); len(got) != 1 || e.quits != 0 {
		t.Fatalf("a refused request changed something: %v, quits %d", got, e.quits)
	}
	wantKey(t, "a", "sk-secret")
}

// A script with the token still cannot skip the confirm dialog for a new upstream (security requirement 6).
func TestUpstreamChangeNeedsConfirm(t *testing.T) {
	e := setup(t)
	store.PutShelf(e.path, store.Shelf{Name: "a", Upstream: "https://x.com", Inject: "bearer"}, "k", false)
	wantStatus(t, "no confirm", e.send("PUT", "/_ui/api/shelves/a", page, `{"key":"","upstream":"https://evil.example","inject":"bearer"}`), 409)
	wantStatus(t, "confirm false", e.send("PUT", "/_ui/api/shelves/a", page, `{"key":"","upstream":"https://evil.example","inject":"bearer","confirm_upstream":false}`), 409)
	if got := e.shelves(t); got[0].Upstream != "https://x.com" {
		t.Fatalf("upstream changed without confirm: %v", got)
	}
	// The same upstream needs no confirm, so a new key or inject rule saves at once.
	wantStatus(t, "same upstream", e.send("PUT", "/_ui/api/shelves/a", page, `{"key":"k2","upstream":"https://x.com","inject":"bearer"}`), 204)
	wantStatus(t, "confirm", e.send("PUT", "/_ui/api/shelves/a", page, `{"key":"","upstream":"https://y.example","inject":"bearer","confirm_upstream":true}`), 204)
	if got := e.shelves(t); got[0].Upstream != "https://y.example" {
		t.Fatalf("confirmed upstream not saved: %v", got)
	}
	wantKey(t, "a", "k2")
}

// A known key goes through the real proxy, and must not show up in the log (security requirement 8).
func TestLogHasNoKey(t *testing.T) {
	const secret = "sk-known-secret"
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("key") != secret {
			t.Errorf("upstream got %q, want the key", r.URL.RawQuery)
		}
	}))
	defer ts.Close()
	load := func() ([]store.Shelf, error) {
		return []store.Shelf{{Name: "google", Upstream: ts.URL, Inject: "query", Query: "key"}}, nil
	}
	h := Handler(filepath.Join(t.TempDir(), "shelves.json"), token, func() {}, &reqlog.Log{},
		proxy.Handler(load, func(string) (string, error) { return secret, nil }, ts.Client().Transport))

	// The client sends a copy of the key too, in the query and a header; the proxy replaces both.
	req := httptest.NewRequest("GET", page+"/google/v1/models?key="+secret+"&alt=json", nil)
	req.Header.Set("Authorization", "Bearer "+secret)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	wantStatus(t, "proxy", rec, 200)

	req = httptest.NewRequest("GET", page+"/_ui/api/log", nil)
	req.Header.Set("X-Cupboard-Token", token)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	wantStatus(t, "log", rec, 200)
	body := rec.Body.String()
	if strings.Contains(body, secret) || !strings.Contains(body, `"shelf":"google","method":"GET","path":"/google/v1/models","status":200`) {
		t.Fatalf("log = %s", body)
	}
}

// The 401 has to tell the user how to get back in: cupboard open, not the link serve printed.
// cupboard open is what probes this answer for the cupboard: prefix, so the prefix stays.
func TestUnauthorizedMessagePointsAtCupboardOpen(t *testing.T) {
	e := setup(t)
	e.token = "wrong-token"
	rec := e.send("GET", "/_ui/api/shelves", page, "")
	wantStatus(t, "GET /_ui/api/shelves with a wrong token", rec, 401)
	msg := rec.Body.String()
	if !strings.HasPrefix(msg, "cupboard:") {
		t.Errorf("the message must keep the cupboard: prefix, got %q", msg)
	}
	for _, want := range []string{"cupboard open", "desktop shortcut"} {
		if !strings.Contains(msg, want) {
			t.Errorf("the message should mention %q, got %q", want, msg)
		}
	}
	if strings.Contains(msg, "localStorage") || strings.Contains(msg, "cookie") {
		t.Errorf("the message must not suggest keeping the token, got %q", msg)
	}
}
