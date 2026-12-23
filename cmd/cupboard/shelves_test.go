package main

import (
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"slices"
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
	cases := []struct {
		name     string
		msystem  string
		wantHint bool
	}{
		{name: "other shell", msystem: "", wantHint: false},
		{name: "git bash", msystem: "MINGW64", wantHint: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			setup(t)
			t.Setenv("MSYSTEM", c.msystem)
			// Test stdin is a pipe, as in Git Bash, so add must not prompt for the key.
			stdout, stderr, code := runCLI(t, "https://api.openai.com\nsk-secret\n", "add", "openai")
			if code != 1 || !strings.Contains(stderr, "--stdin") || strings.Contains(stderr, "Key:") {
				t.Fatalf("code %d, stderr %q", code, stderr)
			}
			hasWinpty := strings.Contains(stderr, "winpty cupboard add openai")
			if hasWinpty != c.wantHint {
				t.Fatalf("winpty hint = %v, want %v; stderr %q", hasWinpty, c.wantHint, stderr)
			}
			if !c.wantHint && strings.Contains(stderr, "winpty") {
				t.Fatalf("unexpected winpty hint in stderr %q", stderr)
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
		})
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
	// Security requirement 1: keys live in the keychain, never in shelves.json.
	path, _, _ := loadShelves()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"sk-g", "sk_test_1"} {
		if strings.Contains(string(data), key) {
			t.Fatalf("shelves.json holds the key %q:\n%s", key, data)
		}
	}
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

func TestListJSON(t *testing.T) {
	setup(t)
	// Empty cupboard prints [].
	stdout, stderr, code := runCLI(t, "", "list", "--json")
	if code != 0 || strings.TrimSpace(stdout) != "[]" {
		t.Fatalf("empty: code %d, stdout %q, stderr %q", code, stdout, stderr)
	}

	// Single shelf.
	if _, stderr, code := runCLI(t, "sk-one", "add", "openai", "--stdin", "--upstream", "https://api.openai.com"); code != 0 {
		t.Fatalf("add openai: code %d, stderr %q", code, stderr)
	}
	stdout, stderr, code = runCLI(t, "", "list", "--json")
	if code != 0 {
		t.Fatalf("one shelf: code %d, stderr %q", code, stderr)
	}
	var got []store.Shelf
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, stdout)
	}
	wantOne := []store.Shelf{{Name: "openai", Upstream: "https://api.openai.com", Inject: "bearer", AllowOrigins: []string{}}}
	if !reflect.DeepEqual(got, wantOne) {
		t.Fatalf("one shelf = %+v, want %+v", got, wantOne)
	}
	// Empty fields are still in the output.
	for _, field := range []string{`"header": ""`, `"query": ""`, `"allow_origins": []`} {
		if !strings.Contains(stdout, field) {
			t.Fatalf("json output misses %s:\n%s", field, stdout)
		}
	}

	// Add a shelf of each remaining inject type and allow_origins.
	if _, stderr, code := runCLI(t, "sk_test_1:", "add", "stripe", "--stdin", "--upstream", "https://api.stripe.com", "--inject", "basic"); code != 0 {
		t.Fatalf("add stripe: code %d, stderr %q", code, stderr)
	}
	if _, stderr, code := runCLI(t, "sk-two", "add", "anthropic", "--stdin", "--upstream", "https://api.anthropic.com",
		"--inject", "header", "--header", "x-api-key"); code != 0 {
		t.Fatalf("add anthropic: code %d, stderr %q", code, stderr)
	}
	if _, stderr, code := runCLI(t, "sk-three", "add", "gemini", "--stdin", "--upstream", "https://example.com/v1",
		"--inject", "query", "--query", "key"); code != 0 {
		t.Fatalf("add gemini: code %d, stderr %q", code, stderr)
	}

	// Set allow_origins on one shelf to verify it appears in --json output.
	path, all, err := loadShelves()
	if err != nil {
		t.Fatal(err)
	}
	all[0].AllowOrigins = []string{"http://localhost:3000"}
	if err := store.SaveShelves(path, all); err != nil {
		t.Fatal(err)
	}

	// Break the keychain to verify list --json does not read it at all.
	keyring.MockInitWithError(errors.New("keychain locked"))

	stdout, stderr, code = runCLI(t, "", "list", "--json")
	if code != 0 {
		t.Fatalf("all types: code %d, stderr %q", code, stderr)
	}
	got = nil
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, stdout)
	}
	wantAll := []store.Shelf{
		{Name: "openai", Upstream: "https://api.openai.com", Inject: "bearer", AllowOrigins: []string{"http://localhost:3000"}},
		{Name: "stripe", Upstream: "https://api.stripe.com", Inject: "basic", AllowOrigins: []string{}},
		{Name: "anthropic", Upstream: "https://api.anthropic.com", Inject: "header", Header: "x-api-key", AllowOrigins: []string{}},
		{Name: "gemini", Upstream: "https://example.com/v1", Inject: "query", Query: "key", AllowOrigins: []string{}},
	}
	if !reflect.DeepEqual(got, wantAll) {
		t.Fatalf("all types = %+v, want %+v", got, wantAll)
	}
	for _, secret := range []string{"sk-one", "sk_test_1:", "sk-two", "sk-three"} {
		if strings.Contains(stdout, secret) {
			t.Fatalf("json output leaks key %q:\n%s", secret, stdout)
		}
	}

	// Extra arguments are refused.
	if _, _, code := runCLI(t, "", "list", "--json", "extra"); code != 2 {
		t.Fatalf("extra arg: code %d, want 2", code)
	}
}

func TestAddForceKeepsAllowOrigins(t *testing.T) {
	setup(t)
	add := func(upstream string) {
		t.Helper()
		if _, stderr, code := runCLI(t, "sk-1", "add", "openai", "--stdin", "--force", "--upstream", upstream); code != 0 {
			t.Fatalf("code %d, stderr %q", code, stderr)
		}
	}
	add("https://api.openai.com")
	path, all, err := loadShelves()
	if err != nil {
		t.Fatal(err)
	}
	all[0].AllowOrigins = []string{"http://localhost:3000"}
	if err := store.SaveShelves(path, all); err != nil {
		t.Fatal(err)
	}
	add("https://api.openai.com")
	if got := shelves(t)[0].AllowOrigins; !slices.Equal(got, all[0].AllowOrigins) {
		t.Fatalf("a new key changed allow_origins to %v", got)
	}
	// The UI sends an empty list to take the access away.
	if err := store.PutShelf(path, store.Shelf{Name: "openai", Upstream: "https://api.openai.com", Inject: "bearer", AllowOrigins: []string{}}, "", true); err != nil {
		t.Fatal(err)
	}
	if got := shelves(t)[0].AllowOrigins; len(got) != 0 {
		t.Fatalf("an empty list kept allow_origins %v", got)
	}
	if err := store.SaveShelves(path, all); err != nil {
		t.Fatal(err)
	}
	// Pages that could use the old server get no access to a new one.
	add("https://other.example")
	if got := shelves(t)[0].AllowOrigins; got != nil {
		t.Fatalf("a new upstream kept allow_origins %v", got)
	}
}
