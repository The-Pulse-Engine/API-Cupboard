package main

import (
	"bytes"
	"strings"
	"testing"
)

func runCLI(t *testing.T, stdin string, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	var out, errOut bytes.Buffer
	code = cli(args, strings.NewReader(stdin), &out, &errOut)
	return out.String(), errOut.String(), code
}

func TestUsage(t *testing.T) {
	for _, args := range [][]string{nil, {"nope"}, {"--bad-flag"}} {
		_, stderr, code := runCLI(t, "", args...)
		if code != 2 || !strings.Contains(stderr, "usage: cupboard") {
			t.Errorf("%v: code %d, stderr %q", args, code, stderr)
		}
	}
	for _, args := range [][]string{
		{"-h"},
		{"--help"},
		{"add", "-h"},
		{"add", "--help"},
		{"doctor", "-h"},
		{"doctor", "--help"},
		{"list", "-h"},
		{"list", "--help"},
		{"remove", "-h"},
		{"remove", "--help"},
		{"rename", "-h"},
		{"rename", "--help"},
		{"run", "-h"},
		{"run", "--help"},
		{"serve", "-h"},
		{"serve", "--help"},
		{"open", "-h"},
		{"open", "--help"},
		{"install-shortcut", "-h"},
		{"install-shortcut", "--help"},
	} {
		_, stderr, code := runCLI(t, "", args...)
		if code != 0 || !strings.Contains(stderr, "usage: cupboard") {
			t.Errorf("%v: code %d, stderr %q", args, code, stderr)
		}
	}
}

func TestVersion(t *testing.T) {
	stdout, _, code := runCLI(t, "", "--version")
	if code != 0 || stdout != "dev\n" {
		t.Fatalf("code %d, stdout %q", code, stdout)
	}
}

func TestResolveVersion(t *testing.T) {
	for _, c := range []struct {
		name, buildTime, recorded, want string
	}{
		{"ldflags wins", "v0.3.0", "v0.2.0", "v0.3.0"},
		{"ldflags wins over devel", "v0.3.0", "(devel)", "v0.3.0"},
		{"recorded version", "dev", "v0.3.0", "v0.3.0"},
		{"recorded pseudo-version", "dev", "v0.0.0-20261207000000-abcdef123456", "v0.0.0-20261207000000-abcdef123456"},
		{"local build", "dev", "(devel)", "dev"},
		{"no build info", "dev", "", "dev"},
		{"empty ldflags, recorded version", "", "v0.1.0", "v0.1.0"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := resolveVersion(c.buildTime, c.recorded); got != c.want {
				t.Errorf("resolveVersion(%q, %q) = %q, want %q", c.buildTime, c.recorded, got, c.want)
			}
		})
	}
}
