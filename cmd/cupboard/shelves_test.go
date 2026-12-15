package main

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/The-Pulse-Engine/API-Cupboard/internal/store"
	"github.com/zalando/go-keyring"
)

// setup points the keychain and shelves.json at test-only places.
func setup(t *testing.T) {
	t.Helper()
	keyring.MockInit()
	dir := t.TempDir()
	t.Setenv("APPDATA", dir)
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
}

func shelves(t *testing.T) []store.Shelf {
	t.Helper()
	_, s, err := loadShelves()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func wantKey(t *testing.T, shelf, want string) {
	t.Helper()
	if got, err := store.ReadKey(shelf); err != nil || got != want {
		t.Fatalf("ReadKey(%q) = %q, %v", shelf, got, err)
	}
}

func TestAddNeedsConsole(t *testing.T) {
	setup(t)
	// Test stdin is a pipe, as in Git Bash, so add must not prompt for the key.
	stdout, stderr, code := runCLI(t, "https://api.openai.com\nsk-secret\n", "add", "openai")
	if code != 1 || !strings.Contains(stderr, "--stdin") || strings.Contains(stderr, "Key:") {
		t.Fatalf("code %d, stderr %q", code, stderr)
	}
	if strings.Contains(stdout+stderr, "sk-secret") {
		t.Fatal("output shows the key")
	}
	if _, err := store.ReadKey("openai"); !errors.Is(err, keyring.ErrNotFound) {
		t.Fatalf("key saved: %v", err)
	}
	if got := shelves(t); got != nil {
		t.Fatalf("shelves = %v", got)
	}
}

func TestAddStdinAndFlags(t *testing.T) {
	setup(t)
	// Flags both before and after the shelf name.
	_, stderr, code := runCLI(t, "sk-g\r\n", "add", "--inject", "query", "gemini",
		"--query", "key", "--stdin", "--upstream", "https://example.com/v1")
	if code != 0 {
		t.Fatalf("code %d, stderr %q", code, stderr)
	}
	wantKey(t, "gemini", "sk-g")
	want := []store.Shelf{{Name: "gemini", Upstream: "https://example.com/v1", Inject: "query", Query: "key"}}
	if got := shelves(t); !reflect.DeepEqual(got, want) {
		t.Fatalf("shelves = %v", got)
	}
	// A Stripe key with no password: the trailing : makes it user:password.
	if _, stderr, code := runCLI(t, "sk_test_1:", "add", "stripe", "--inject", "basic", "--stdin", "--upstream", "https://api.stripe.com"); code != 0 {
		t.Fatalf("basic: code %d, stderr %q", code, stderr)
	}
	wantKey(t, "stripe", "sk_test_1:")
}

func TestAddRefuses(t *testing.T) {
	cases := map[string]struct {
		stdin string
		args  []string
	}{
		"http upstream":     {"k", []string{"add", "openai", "--stdin", "--upstream", "http://api.openai.com"}},
		"bad name":          {"k", []string{"add", "Open/AI", "--stdin", "--upstream", "https://x.com"}},
		"header no name":    {"k", []string{"add", "a", "--stdin", "--upstream", "https://x.com", "--inject", "header"}},
		"empty key":         {"\r\n", []string{"add", "a", "--stdin", "--upstream", "https://x.com"}},
		"stdin no upstream": {"k", []string{"add", "a", "--stdin"}},
		"two-line key":      {"line1\nline2\n", []string{"add", "a", "--stdin", "--upstream", "https://x.com"}},
		"key with NUL":      {"sk\x00x", []string{"add", "a", "--stdin", "--upstream", "https://x.com"}},
		"basic no colon":    {"sk_test_1", []string{"add", "a", "--stdin", "--upstream", "https://x.com", "--inject", "basic"}},
	}
	for name, c := range cases {
		setup(t)
		if _, _, code := runCLI(t, c.stdin, c.args...); code != 1 {
			t.Errorf("%s: code %d", name, code)
		}
		if got := shelves(t); got != nil {
			t.Errorf("%s: shelves = %v", name, got)
		}
	}
}

func TestAddExisting(t *testing.T) {
	setup(t)
	runCLI(t, "old", "add", "a", "--stdin", "--upstream", "https://x.com")
	if _, stderr, code := runCLI(t, "new", "add", "a", "--stdin", "--upstream", "https://y.com"); code != 1 || !strings.Contains(stderr, "--force") {
		t.Fatalf("code %d, stderr %q", code, stderr)
	}
	wantKey(t, "a", "old")
	if _, _, code := runCLI(t, "new", "add", "a", "--stdin", "--force", "--upstream", "https://y.com"); code != 0 {
		t.Fatalf("--force: code %d", code)
	}
	wantKey(t, "a", "new")
	if got := shelves(t); len(got) != 1 || got[0].Upstream != "https://y.com" {
		t.Fatalf("shelves = %v", got)
	}
}

func TestAddKeychainFails(t *testing.T) {
	setup(t)
	keyring.MockInitWithError(errors.New("keychain locked"))
	if _, _, code := runCLI(t, "k", "add", "a", "--stdin", "--upstream", "https://x.com"); code != 1 {
		t.Fatalf("code %d", code)
	}
	if got := shelves(t); got != nil {
		t.Fatalf("shelves.json changed: %v", got)
	}
}

func TestList(t *testing.T) {
	setup(t)
	if stdout, _, code := runCLI(t, "", "list"); code != 0 || !strings.Contains(stdout, "cupboard add") {
		t.Fatalf("empty: code %d, stdout %q", code, stdout)
	}
	runCLI(t, "sk-one", "add", "openai", "--stdin", "--upstream", "https://api.openai.com")
	runCLI(t, "sk-two", "add", "anthropic", "--stdin", "--upstream", "https://api.anthropic.com",
		"--inject", "header", "--header", "x-api-key")
	stdout, _, code := runCLI(t, "", "list")
	if code != 0 {
		t.Fatalf("code %d", code)
	}
	for _, want := range []string{"openai", "https://api.openai.com", "bearer", "anthropic", "header x-api-key"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("list misses %q:\n%s", want, stdout)
		}
	}
	if strings.Contains(stdout, "sk-") {
		t.Errorf("list shows a key:\n%s", stdout)
	}
}

func TestListJSON(t *testing.T) {
	setup(t)

	// Empty cupboard prints [].
	stdout, stderr, code := runCLI(t, "", "list", "--json")
	if code != 0 || stderr != "" {
		t.Fatalf("empty: code %d, stderr %q", code, stderr)
	}
	if strings.TrimSpace(stdout) != "[]" {
		t.Fatalf("empty stdout = %q, want []", stdout)
	}

	// One shelf.
	if _, stderr, code := runCLI(t, "sk-one", "add", "openai", "--stdin", "--upstream", "https://api.openai.com"); code != 0 {
		t.Fatalf("add openai: code %d, stderr %q", code, stderr)
	}
	stdout, stderr, code = runCLI(t, "", "list", "--json")
	if code != 0 || stderr != "" {
		t.Fatalf("one shelf: code %d, stderr %q", code, stderr)
	}
	var got []store.Shelf
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("unmarshal one shelf: %v\n%s", err, stdout)
	}
	wantOne := []store.Shelf{{Name: "openai", Upstream: "https://api.openai.com", Inject: "bearer"}}
	if !reflect.DeepEqual(got, wantOne) {
		t.Fatalf("one shelf = %+v, want %+v", got, wantOne)
	}
	if strings.Contains(stdout, "sk-one") {
		t.Fatalf("output shows key: %s", stdout)
	}

	// Each inject type and allow_origins, without reading the keychain.
	path, err := store.ShelvesPath()
	if err != nil {
		t.Fatal(err)
	}
	wantAll := []store.Shelf{
		{Name: "openai", Upstream: "https://api.openai.com", Inject: "bearer", AllowOrigins: []string{"http://localhost:3000"}},
		{Name: "stripe", Upstream: "https://api.stripe.com", Inject: "basic"},
		{Name: "anthropic", Upstream: "https://api.anthropic.com", Inject: "header", Header: "x-api-key"},
		{Name: "gemini", Upstream: "https://example.com/v1", Inject: "query", Query: "key"},
	}
	if err := store.SaveShelves(path, wantAll); err != nil {
		t.Fatal(err)
	}
	keyring.MockInitWithError(errors.New("keychain locked"))

	stdout, stderr, code = runCLI(t, "", "list", "--json")
	if code != 0 || stderr != "" {
		t.Fatalf("all types: code %d, stderr %q", code, stderr)
	}
	var raw []map[string]any
	if err := json.Unmarshal([]byte(stdout), &raw); err != nil {
		t.Fatalf("unmarshal raw: %v\n%s", err, stdout)
	}
	if len(raw) != len(wantAll) {
		t.Fatalf("len = %d, want %d", len(raw), len(wantAll))
	}
	if gotHeader, _ := raw[2]["header"].(string); gotHeader != "x-api-key" {
		t.Errorf("header = %v, want x-api-key", raw[2]["header"])
	}
	if gotQuery, _ := raw[3]["query"].(string); gotQuery != "key" {
		t.Errorf("query = %v, want key", raw[3]["query"])
	}
	if _, ok := raw[0]["allow_origins"]; !ok {
		t.Errorf("missing allow_origins in %v", raw[0])
	}
	got = nil
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("unmarshal all: %v\n%s", err, stdout)
	}
	if !reflect.DeepEqual(got, wantAll) {
		t.Fatalf("all types = %+v, want %+v", got, wantAll)
	}
	if strings.Contains(stdout, "sk-one") {
		t.Fatalf("output shows key: %s", stdout)
	}

	if _, stderr, code := runCLI(t, "", "list", "extra"); code != 2 || !strings.Contains(stderr, "usage: cupboard list [--json]") {
		t.Fatalf("extra arg: code %d, stderr %q", code, stderr)
	}
	if _, stderr, code := runCLI(t, "", "list", "--help"); code != 0 || !strings.Contains(stderr, "--json") {
		t.Fatalf("help: code %d, stderr %q", code, stderr)
	}
}

func TestRemove(t *testing.T) {
	setup(t)
	runCLI(t, "k1", "add", "a", "--stdin", "--upstream", "https://x.com")
	runCLI(t, "k2", "add", "b", "--stdin", "--upstream", "https://y.com")
	if _, stderr, code := runCLI(t, "", "remove", "a"); code != 0 {
		t.Fatalf("code %d, stderr %q", code, stderr)
	}
	if _, err := store.ReadKey("a"); !errors.Is(err, keyring.ErrNotFound) {
		t.Fatalf("key still there: %v", err)
	}
	if got := shelves(t); len(got) != 1 || got[0].Name != "b" {
		t.Fatalf("shelves = %v", got)
	}
	wantKey(t, "b", "k2")
}

func TestRemoveMissing(t *testing.T) {
	setup(t)
	if _, stderr, code := runCLI(t, "", "remove", "nope"); code != 1 || !strings.Contains(stderr, `"nope" does not exist`) {
		t.Fatalf("code %d, stderr %q", code, stderr)
	}
	// The key is gone from the keychain but the shelf is still listed.
	runCLI(t, "k", "add", "a", "--stdin", "--upstream", "https://x.com")
	store.DeleteKey("a")
	if _, stderr, code := runCLI(t, "", "remove", "a"); code != 0 {
		t.Fatalf("code %d, stderr %q", code, stderr)
	}
	if got := shelves(t); len(got) != 0 {
		t.Fatalf("shelves = %v", got)
	}
}

func TestAddKeyInUpstream(t *testing.T) {
	for key, upstream := range map[string]string{
		"AIzaSecret123": "https://example.com/v1?key=AIzaSecret123",
		"abc+def/ghi=":  "https://example.com/v1?key=abc%2Bdef%2Fghi%3D", // %-encoded in the URL
	} {
		setup(t)
		_, stderr, code := runCLI(t, key, "add", "gemini", "--stdin", "--upstream", upstream)
		if code != 1 || !strings.Contains(stderr, "contains the key") || strings.Contains(stderr, key) {
			t.Fatalf("%s: code %d, stderr %q", key, code, stderr)
		}
		if got := shelves(t); got != nil {
			t.Fatalf("%s: shelves = %v", key, got)
		}
	}
}

func TestRename(t *testing.T) {
	setup(t)
	runCLI(t, "k", "add", "a", "--stdin", "--upstream", "https://x.com")
	stdout, stderr, code := runCLI(t, "", "rename", "a", "b")
	if code != 0 {
		t.Fatalf("code %d, stderr %q", code, stderr)
	}
	if !strings.Contains(stdout, "cupboard.toml") {
		t.Errorf("no reminder about cupboard.toml: %q", stdout)
	}
	wantKey(t, "b", "k")
	if got := shelves(t); len(got) != 1 || got[0].Name != "b" || got[0].Upstream != "https://x.com" {
		t.Fatalf("shelves = %v", got)
	}
}

func TestRenameRefuses(t *testing.T) {
	cases := map[string]struct {
		args []string
		code int
		want string
		not  string
	}{
		"existing target": {[]string{"rename", "a", "b"}, 1, "already exists", "--force"},
		"invalid name":    {[]string{"rename", "a", "Bad/Name"}, 1, "shelf name", ""},
		"missing shelf":   {[]string{"rename", "nope", "c"}, 1, "does not exist", ""},
		"wrong args":      {[]string{"rename", "a"}, 2, "usage: cupboard rename", ""},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			setup(t)
			runCLI(t, "k1", "add", "a", "--stdin", "--upstream", "https://x.com")
			runCLI(t, "k2", "add", "b", "--stdin", "--upstream", "https://y.com")
			_, stderr, code := runCLI(t, "", c.args...)
			if code != c.code {
				t.Errorf("code %d, want %d", code, c.code)
			}
			if !strings.Contains(stderr, c.want) {
				t.Errorf("stderr %q misses %q", stderr, c.want)
			}
			if c.not != "" && strings.Contains(stderr, c.not) {
				t.Errorf("stderr %q offers %q, which rename does not have", stderr, c.not)
			}
			wantKey(t, "a", "k1")
			wantKey(t, "b", "k2")
			if got := shelves(t); len(got) != 2 {
				t.Errorf("shelves = %v", got)
			}
		})
	}
}

func TestRemoveKeepsShelfWhenKeychainFails(t *testing.T) {
	setup(t)
	runCLI(t, "k", "add", "a", "--stdin", "--upstream", "https://x.com")
	keyring.MockInitWithError(errors.New("keychain locked"))
	if _, stderr, code := runCLI(t, "", "remove", "a"); code != 1 || !strings.Contains(stderr, "keychain locked") {
		t.Fatalf("code %d, stderr %q", code, stderr)
	}
	if got := shelves(t); len(got) != 1 {
		t.Fatalf("shelf removed although its key was not: %v", got)
	}
}
