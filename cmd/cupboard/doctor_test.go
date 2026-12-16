package main

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/The-Pulse-Engine/API-Cupboard/internal/store"
	"github.com/zalando/go-keyring"
)

func freePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	return port
}

func saveTestShelves(t *testing.T, content string) string {
	t.Helper()
	path, err := store.ShelvesPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestDoctorUsage(t *testing.T) {
	for _, args := range [][]string{{"doctor", "--port", "0"}, {"doctor", "--port", "70000"}, {"doctor", "extra"}} {
		if _, stderr, code := runCLI(t, "", args...); code != 2 || !strings.Contains(stderr, "usage: cupboard doctor") {
			t.Errorf("%v: code %d, stderr %q", args, code, stderr)
		}
	}
}

func TestDoctorAllOK(t *testing.T) {
	setup(t)
	key1 := "sk-openai-secret-alpha"
	key2 := "sk-anthropic-secret-beta"
	runCLI(t, key1, "add", "openai", "--stdin", "--upstream", "https://api.openai.com")
	runCLI(t, key2, "add", "anthropic", "--stdin", "--upstream", "https://api.anthropic.com",
		"--inject", "header", "--header", "x-api-key")
	port := freePort(t)

	stdout, stderr, code := runCLI(t, "", "doctor", "--port", fmt.Sprint(port))
	if code != 0 || stderr != "" {
		t.Fatalf("code %d, stderr %q\nstdout:\n%s", code, stderr, stdout)
	}
	lines := strings.Split(strings.TrimSpace(stdout), "\n")
	if len(lines) != 5 {
		t.Fatalf("got %d lines, want 5:\n%s", len(lines), stdout)
	}
	for _, line := range lines {
		if !strings.HasPrefix(line, "OK ") {
			t.Errorf("expected OK line, got %q", line)
		}
		if strings.Contains(line, "keys:") && line != "OK   keys: all 2 shelves have keys in the keychain" {
			t.Fatalf("unexpected keys line: %q", line)
		}
	}
	for _, secret := range []string{key1, "sk-openai", "alpha", key2, "sk-anthropic", "beta"} {
		if strings.Contains(stdout+stderr, secret) {
			t.Fatalf("output leaks secret %q:\n%s", secret, stdout)
		}
	}
}

func TestDoctorRunningServeIsOK(t *testing.T) {
	setup(t)
	runCLI(t, "sk-secret", "add", "openai", "--stdin", "--upstream", "https://api.openai.com")
	port := freePort(t)

	done := make(chan int, 1)
	go func() {
		done <- cli([]string{"serve", "--port", fmt.Sprint(port)}, strings.NewReader(""), io.Discard, io.Discard)
	}()
	tok := ""
	for start := time.Now(); tok == ""; tok = uiToken(t) {
		if time.Since(start) > 5*time.Second {
			t.Fatal("serve did not write the UI link")
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Cleanup(func() {
		page := fmt.Sprintf("http://127.0.0.1:%d", port)
		req, _ := http.NewRequest("POST", page+"/_ui/api/quit", nil)
		req.Header.Set("Origin", page)
		req.Header.Set("X-Cupboard-Token", tok)
		if resp, err := http.DefaultClient.Do(req); err == nil {
			resp.Body.Close()
		}
		<-done
	})

	stdout, stderr, code := runCLI(t, "", "doctor", "--port", fmt.Sprint(port))
	if code != 0 || stderr != "" {
		t.Fatalf("code %d, stderr %q\nstdout:\n%s", code, stderr, stdout)
	}
	if !strings.Contains(stdout, "cupboard serve answering") {
		t.Fatalf("expected cupboard serve check in stdout:\n%s", stdout)
	}
}

func TestDoctorFailures(t *testing.T) {
	t.Run("keychain unreachable", func(t *testing.T) {
		setup(t)
		saveTestShelves(t, `[]`)
		keyring.MockInitWithError(errors.New("The name org.freedesktop.secrets was not provided by any .service files"))
		port := freePort(t)

		stdout, _, code := runCLI(t, "", "doctor", "--port", fmt.Sprint(port))
		if code != 1 {
			t.Fatalf("code %d, want 1\n%s", code, stdout)
		}
		if !strings.Contains(stdout, "no Secret Service found: start gnome-keyring or kwallet, see README") {
			t.Fatalf("missing Secret Service fix:\n%s", stdout)
		}
	})

	t.Run("missing shelves file", func(t *testing.T) {
		setup(t)
		port := freePort(t)

		stdout, _, code := runCLI(t, "", "doctor", "--port", fmt.Sprint(port))
		if code != 1 {
			t.Fatalf("code %d, want 1\n%s", code, stdout)
		}
		if !strings.Contains(stdout, "does not exist") || !strings.Contains(stdout, "cupboard add") {
			t.Fatalf("missing shelves fix:\n%s", stdout)
		}
	})

	t.Run("invalid json shelves file", func(t *testing.T) {
		setup(t)
		saveTestShelves(t, `{bad`)
		port := freePort(t)

		stdout, _, code := runCLI(t, "", "doctor", "--port", fmt.Sprint(port))
		if code != 1 {
			t.Fatalf("code %d, want 1\n%s", code, stdout)
		}
		if !strings.Contains(stdout, "FAIL shelves:") || !strings.Contains(stdout, "JSON") {
			t.Fatalf("missing invalid JSON message:\n%s", stdout)
		}
	})

	t.Run("missing key in keychain", func(t *testing.T) {
		setup(t)
		runCLI(t, "sk-openai-hidden", "add", "openai", "--stdin", "--upstream", "https://api.openai.com")
		runCLI(t, "sk-anthropic-hidden", "add", "anthropic", "--stdin", "--upstream", "https://api.anthropic.com",
			"--inject", "header", "--header", "x-api-key")
		if err := store.DeleteKey("anthropic"); err != nil {
			t.Fatal(err)
		}
		port := freePort(t)

		stdout, _, code := runCLI(t, "", "doctor", "--port", fmt.Sprint(port))
		if code != 1 {
			t.Fatalf("code %d, want 1\n%s", code, stdout)
		}
		var keysLine string
		for _, line := range strings.Split(stdout, "\n") {
			if strings.HasPrefix(line, "FAIL keys:") {
				keysLine = line
				break
			}
		}
		for _, want := range []string{"anthropic", "cupboard add anthropic", "--inject header --header x-api-key"} {
			if !strings.Contains(keysLine, want) {
				t.Fatalf("FAIL keys line %q misses %q\n%s", keysLine, want, stdout)
			}
		}
		if strings.Contains(stdout, "sk-openai-hidden") || strings.Contains(stdout, "sk-anthropic-hidden") {
			t.Fatalf("output leaks key:\n%s", stdout)
		}
	})

	t.Run("non-https upstream", func(t *testing.T) {
		setup(t)
		saveTestShelves(t, `[{"name":"openai","upstream":"http://api.openai.com","inject":"bearer"}]`)
		if err := store.SaveKey("openai", "sk-secret"); err != nil {
			t.Fatal(err)
		}
		port := freePort(t)

		stdout, _, code := runCLI(t, "", "doctor", "--port", fmt.Sprint(port))
		if code != 1 {
			t.Fatalf("code %d, want 1\n%s", code, stdout)
		}
		if !strings.Contains(stdout, "FAIL upstreams:") || !strings.Contains(stdout, "openai") || !strings.Contains(stdout, "https://") {
			t.Fatalf("missing https fix:\n%s", stdout)
		}
	})

	t.Run("port used by another program", func(t *testing.T) {
		setup(t)
		saveTestShelves(t, `[]`)
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer l.Close()
		srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
		})}
		go srv.Serve(l)
		defer srv.Close()
		port := l.Addr().(*net.TCPAddr).Port

		stdout, _, code := runCLI(t, "", "doctor", "--port", fmt.Sprint(port))
		if code != 1 {
			t.Fatalf("code %d, want 1\n%s", code, stdout)
		}
		if !strings.Contains(stdout, "FAIL port:") || !strings.Contains(stdout, "another program") {
			t.Fatalf("missing port-in-use fix:\n%s", stdout)
		}
	})
}
