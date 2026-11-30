package proxy

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/The-Pulse-Engine/API-Cupboard/internal/store"
	"github.com/zalando/go-keyring"
)

// seen is what the test upstream received.
type seen struct {
	method, uri, host, body string
	header                  http.Header
}

// upstream starts a TLS test server that records each request.
func upstream(t *testing.T) (*httptest.Server, *[]seen) {
	t.Helper()
	var got []seen
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got = append(got, seen{r.Method, r.URL.RequestURI(), r.Host, string(body), r.Header.Clone()})
		w.Header().Set("Access-Control-Allow-Origin", "*") // some APIs do this
		io.WriteString(w, "from upstream")
	}))
	t.Cleanup(ts.Close)
	return ts, &got
}

func shelvesFor(ts *httptest.Server) func() ([]store.Shelf, error) {
	return func() ([]store.Shelf, error) {
		return []store.Shelf{
			{Name: "openai", Upstream: ts.URL + "/v1", Inject: "bearer"},
			{Name: "root", Upstream: ts.URL, Inject: "bearer", AllowOrigins: []string{"http://localhost:3000"}},
			{Name: "basic", Upstream: ts.URL, Inject: "basic"},
			{Name: "custom", Upstream: ts.URL, Inject: "header", Header: "x-api-key"},
			{Name: "nokey", Upstream: ts.URL, Inject: "bearer"},
			{Name: "google", Upstream: ts.URL + "/v1?alt=json", Inject: "query", Query: "key"},
		}, nil
	}
}

var testKeys = map[string]string{"openai": "sk-openai", "root": "sk-root", "basic": "user:pass", "custom": "ck-custom", "google": "gk/+ x&y"}

// readTestKey stands in for the keychain.
func readTestKey(shelf string) (string, error) {
	if key, ok := testKeys[shelf]; ok {
		return key, nil
	}
	return "", keyring.ErrNotFound
}

func send(h http.Handler, method, target, body string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, target, strings.NewReader(body)))
	return rec
}

func TestRoutesToUpstream(t *testing.T) {
	ts, got := upstream(t)
	h := Handler(shelvesFor(ts), readTestKey, ts.Client().Transport)
	host := strings.TrimPrefix(ts.URL, "https://")
	cases := []struct{ method, target, body, wantURI string }{
		{"POST", "/openai/chat?limit=2&q=a%20b", `{"x":1}`, "/v1/chat?limit=2&q=a%20b"},
		{"GET", "/openai/models", "", "/v1/models"},
		{"GET", "/openai", "", "/v1"},
		{"GET", "/openai/", "", "/v1/"},
		{"GET", "/openai/a%2Fb", "", "/v1/a%2Fb"}, // an encoded slash stays encoded
		{"GET", "/root/x", "", "/x"},
	}
	for _, c := range cases {
		rec := send(h, c.method, c.target, c.body)
		if rec.Code != 200 || rec.Body.String() != "from upstream" {
			t.Fatalf("%s: status %d, body %q", c.target, rec.Code, rec.Body)
		}
		last := (*got)[len(*got)-1]
		if last.method != c.method || last.uri != c.wantURI || last.host != host || last.body != c.body {
			t.Errorf("%s: upstream got %s %s, Host %s, body %q", c.target, last.method, last.uri, last.host, last.body)
		}
	}
}

func TestRefusesBadPaths(t *testing.T) {
	ts, got := upstream(t)
	h := Handler(shelvesFor(ts), readTestKey, ts.Client().Transport)
	for target, want := range map[string]int{
		"/unknown/x":             404,
		"/OpenAI/x":              404,
		"/%6fpenai/x":            404, // an encoded shelf name
		"/open%2fai/x":           404,
		"/%2e%2e/x":              404,
		"/":                      404,
		"/-x/y":                  404,
		"/openai/..%2f..%2fx":    400,
		"/openai/../root/x":      400,
		"/openai/./x":            400,
		"/openai/a/%2e%2e/b":     400,
		"/openai/..%2f%2e%2e%2f": 400,
	} {
		if rec := send(h, "GET", target, ""); rec.Code != want {
			t.Errorf("%s: status %d, want %d", target, rec.Code, want)
		}
	}
	if len(*got) != 0 {
		t.Fatalf("upstream got %d requests, want 0: %+v", len(*got), *got)
	}
}

// A hand-edited shelves.json with an http:// upstream must never be used.
func TestNeverForwardsInClearText(t *testing.T) {
	var hits atomic.Int32
	plain := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
	defer plain.Close()

	path := filepath.Join(t.TempDir(), "shelves.json")
	raw := `[{"name": "openai", "upstream": "` + plain.URL + `", "inject": "bearer"}]`
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	fromFile := Handler(func() ([]store.Shelf, error) { return store.LoadShelves(path) }, readTestKey, nil)
	if rec := send(fromFile, "GET", "/openai/x", ""); rec.Code != 500 {
		t.Errorf("from shelves.json: status %d, want 500", rec.Code)
	}
	// The check in the handler itself, for a loader that skipped validation.
	unchecked := Handler(func() ([]store.Shelf, error) {
		return []store.Shelf{{Name: "openai", Upstream: plain.URL, Inject: "bearer"}}, nil
	}, readTestKey, nil)
	if rec := send(unchecked, "GET", "/openai/x", ""); rec.Code != 502 {
		t.Errorf("unchecked: status %d, want 502", rec.Code)
	}
	if n := hits.Load(); n != 0 {
		t.Fatalf("the http upstream got %d requests", n)
	}
}

func TestUpstreamDownHidesTheURL(t *testing.T) {
	ts, _ := upstream(t)
	h := Handler(func() ([]store.Shelf, error) {
		return []store.Shelf{{Name: "openai", Upstream: ts.URL + "/v1?key=sk-secret", Inject: "bearer"}}, nil
	}, readTestKey, ts.Client().Transport)
	ts.Close()
	rec := send(h, "GET", "/openai/x", "")
	body := rec.Body.String()
	// The cause (a refused connection) is shown, so the user can tell what went wrong.
	if rec.Code != 502 || !strings.Contains(body, `shelf "openai"`) || !strings.Contains(body, "dial tcp") {
		t.Fatalf("status %d, body %q", rec.Code, body)
	}
	if strings.Contains(body, "sk-secret") || strings.Contains(body, "/v1") {
		t.Fatalf("the error shows the upstream URL: %q", body)
	}
}

func TestOriginCheck(t *testing.T) {
	ts, got := upstream(t)
	var reads int
	h := Handler(shelvesFor(ts), func(shelf string) (string, error) { reads++; return readTestKey(shelf) }, ts.Client().Transport)
	cases := []struct {
		name, shelf string
		header      http.Header
		wantCode    int
		wantACAO    string
	}{
		{"no Origin (SDK, curl)", "openai", nil, 200, ""},
		{"same-site fetch", "openai", http.Header{"Sec-Fetch-Site": {"same-site"}}, 200, ""},
		{"blocked origin", "openai", http.Header{"Origin": {"https://evil.example"}}, 403, ""},
		{"null origin", "root", http.Header{"Origin": {"null"}}, 403, ""},
		{"origin allowed on another shelf", "openai", http.Header{"Origin": {"http://localhost:3000"}}, 403, ""},
		{"cross-site with no Origin (an image load)", "openai", http.Header{"Sec-Fetch-Site": {"cross-site"}}, 403, ""},
		{"allowed origin", "root", http.Header{"Origin": {"http://localhost:3000"}}, 200, "http://localhost:3000"},
	}
	for _, c := range cases {
		before, readsBefore := len(*got), reads
		req := httptest.NewRequest("GET", "/"+c.shelf+"/x", nil)
		maps.Copy(req.Header, c.header)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != c.wantCode {
			t.Errorf("%s: status %d, want %d", c.name, rec.Code, c.wantCode)
		}
		// The upstream sends *, and the proxy must replace it.
		if acao := rec.Header().Get("Access-Control-Allow-Origin"); acao != c.wantACAO {
			t.Errorf("%s: Access-Control-Allow-Origin %q, want %q", c.name, acao, c.wantACAO)
		}
		if forwarded := len(*got) > before; forwarded != (c.wantCode == 200) {
			t.Errorf("%s: forwarded = %v", c.name, forwarded)
		}
		if readKey := reads > readsBefore; readKey != (c.wantCode == 200) {
			t.Errorf("%s: read the key = %v", c.name, readKey)
		}
	}
}

func TestPreflight(t *testing.T) {
	ts, got := upstream(t)
	noKey := func(string) (string, error) { t.Error("a preflight read the key"); return "", nil }
	h := Handler(shelvesFor(ts), noKey, ts.Client().Transport)
	preflight := func(shelf, origin string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("OPTIONS", "/"+shelf+"/chat", nil)
		req.Header.Set("Origin", origin)
		req.Header.Set("Access-Control-Request-Method", "POST")
		req.Header.Set("Access-Control-Request-Headers", "authorization, content-type")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	rec := preflight("root", "http://localhost:3000")
	if rec.Code != 204 {
		t.Fatalf("allowed preflight: status %d", rec.Code)
	}
	for k, v := range map[string]string{
		"Access-Control-Allow-Origin":  "http://localhost:3000",
		"Access-Control-Allow-Methods": "POST",
		"Access-Control-Allow-Headers": "authorization, content-type",
		"Vary":                         "Origin",
	} {
		if got := rec.Header().Get(k); got != v {
			t.Errorf("allowed preflight: %s = %q, want %q", k, got, v)
		}
	}
	if rec := preflight("root", "https://evil.example"); rec.Code != 403 || rec.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Errorf("blocked preflight: status %d, headers %v", rec.Code, rec.Header())
	}
	if len(*got) != 0 {
		t.Fatalf("the upstream got a preflight: %+v", *got)
	}
}

func TestInjectsKeyAndStripsClientCredentials(t *testing.T) {
	ts, got := upstream(t)
	h := Handler(shelvesFor(ts), readTestKey, ts.Client().Transport)
	cases := []struct {
		shelf string
		want  http.Header // headers the upstream must get; "" means absent
	}{
		{"openai", http.Header{"Authorization": {"Bearer sk-openai"}}},
		{"basic", http.Header{"Authorization": {"Basic dXNlcjpwYXNz"}}}, // base64("user:pass")
		{"custom", http.Header{"X-Api-Key": {"ck-custom"}, "Authorization": {""}}},
	}
	for _, c := range cases {
		for _, connection := range []string{"", "x-api-key"} {
			req := httptest.NewRequest("GET", "/"+c.shelf+"/x", nil)
			// What an SDK with a dummy key, a browser, or an attacker might send.
			req.Header["Authorization"] = []string{"Bearer unused", "Bearer second"}
			req.Header.Set("Proxy-Authorization", "Basic c3RvbGVu")
			req.Header.Set("Cookie", "session=abc")
			req.Header.Set("X-Api-Key", "unused")
			// Naming the header in Connection must not remove the injected key.
			req.Header.Set("Connection", connection)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != 200 {
				t.Fatalf("%s: status %d, body %q", c.shelf, rec.Code, rec.Body)
			}
			hdr := (*got)[len(*got)-1].header
			for k, v := range c.want {
				if v[0] == "" && len(hdr.Values(k)) != 0 {
					t.Errorf("%s: upstream got %s %q, want none", c.shelf, k, hdr.Values(k))
				} else if v[0] != "" && !slices.Equal(hdr.Values(k), v) {
					t.Errorf("%s: upstream got %s %q, want %q", c.shelf, k, hdr.Values(k), v)
				}
			}
			for _, k := range []string{"Proxy-Authorization", "Cookie"} {
				if hdr.Get(k) != "" {
					t.Errorf("%s: upstream got %s %q", c.shelf, k, hdr.Get(k))
				}
			}
			if strings.Contains(fmt.Sprint(hdr.Values("Authorization")), "unused") {
				t.Errorf("%s: the dummy key reached the upstream: %v", c.shelf, hdr)
			}
		}
	}
}

func TestMissingKey(t *testing.T) {
	ts, got := upstream(t)
	rec := send(Handler(shelvesFor(ts), readTestKey, ts.Client().Transport), "GET", "/nokey/x", "")
	if body := rec.Body.String(); rec.Code != 502 || !strings.Contains(body, `shelf "nokey" has no key`) || !strings.Contains(body, "cupboard add nokey --force --upstream URL --inject bearer,") {
		t.Errorf("status %d, body %q", rec.Code, body)
	}
	// The command keeps the shelf's mode, so following it does not turn a query shelf into bearer.
	noKey := func(string) (string, error) { return "", keyring.ErrNotFound }
	rec = send(Handler(shelvesFor(ts), noKey, ts.Client().Transport), "GET", "/google/x", "")
	if body := rec.Body.String(); !strings.Contains(body, "--inject query --query key,") {
		t.Errorf("query shelf: body %q", body)
	}
	// Proxy errors never show the upstream URL, which a hand-edited shelves.json can fill with a secret.
	if body := rec.Body.String(); strings.Contains(body, strings.TrimPrefix(ts.URL, "https://")) || strings.Contains(body, "alt=json") {
		t.Errorf("the message shows the upstream URL: %q", body)
	}
	rec = send(Handler(shelvesFor(ts), noKey, ts.Client().Transport), "GET", "/custom/x", "")
	if body := rec.Body.String(); !strings.Contains(body, "--inject header --header x-api-key,") {
		t.Errorf("header shelf: body %q", body)
	}
	locked := func(string) (string, error) { return "", errors.New("the keychain is locked") }
	rec = send(Handler(shelvesFor(ts), locked, ts.Client().Transport), "GET", "/openai/x", "")
	if body := rec.Body.String(); rec.Code != 502 || !strings.Contains(body, `shelf "openai"`) || !strings.Contains(body, "the keychain is locked") {
		t.Errorf("status %d, body %q", rec.Code, body)
	}
	if len(*got) != 0 {
		t.Fatalf("the upstream got %d requests without a key", len(*got))
	}
}

// cupboard add --force changes the key; the running proxy must use the new one.
func TestReadsKeyForEachRequest(t *testing.T) {
	ts, got := upstream(t)
	key := "sk-old"
	h := Handler(shelvesFor(ts), func(string) (string, error) { return key, nil }, ts.Client().Transport)
	send(h, "GET", "/openai/x", "")
	key = "sk-new"
	send(h, "GET", "/openai/x", "")
	if len(*got) != 2 || (*got)[1].header.Get("Authorization") != "Bearer sk-new" {
		t.Fatalf("upstream got %+v", *got)
	}
}

func TestInjectsQueryParameter(t *testing.T) {
	ts, got := upstream(t)
	h := Handler(shelvesFor(ts), readTestKey, ts.Client().Transport)
	const key = "key=gk%2F%2B+x%26y" // "gk/+ x&y", escaped
	for target, wantURI := range map[string]string{
		"/google/x":                              "/v1/x?alt=json&" + key,
		"/google/x?b=2&a=1%20z&c":                "/v1/x?alt=json&b=2&a=1%20z&c&" + key, // others unchanged
		"/google/x?key=dummy&b=2&key=again":      "/v1/x?alt=json&b=2&" + key,           // replaced, not added
		"/google/x?k%65y=dummy&KEY=other&keys=1": "/v1/x?alt=json&KEY=other&keys=1&" + key,
	} {
		req := httptest.NewRequest("GET", target, nil)
		req.Header.Set("Authorization", "Bearer unused")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != 200 {
			t.Fatalf("%s: status %d", target, rec.Code)
		}
		last := (*got)[len(*got)-1]
		if last.uri != wantURI {
			t.Errorf("%s: upstream got %s, want %s", target, last.uri, wantURI)
		}
		if a := last.header.Get("Authorization"); a != "" {
			t.Errorf("%s: upstream got Authorization %q", target, a)
		}
	}
}

func TestSetQueryWithoutOtherParameters(t *testing.T) {
	for raw, want := range map[string]string{"": "key=v", "key=old": "key=v", "a=1&&b=2": "a=1&b=2&key=v"} {
		if got := setQuery(raw, "key", "v"); got != want {
			t.Errorf("setQuery(%q) = %q, want %q", raw, got, want)
		}
	}
}

// With query injection the upstream URL holds the key, so errors must never show it.
func TestUpstreamDownHidesTheQueryKey(t *testing.T) {
	ts, _ := upstream(t)
	h := Handler(shelvesFor(ts), readTestKey, ts.Client().Transport)
	ts.Close()
	rec := send(h, "GET", "/google/x", "")
	if body := rec.Body.String(); rec.Code != 502 || strings.Contains(body, "gk") || strings.Contains(body, "key=") {
		t.Fatalf("status %d, body %q", rec.Code, body)
	}
}
