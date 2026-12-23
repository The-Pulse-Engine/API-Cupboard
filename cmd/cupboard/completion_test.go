package main

import (
	"regexp"
	"strings"
	"testing"
)

func TestCompletion(t *testing.T) {
	// A new command must be in the usage text and in the scripts.
	var inUsage []string
	commands, _, _ := strings.Cut(usage, "\nflags:")
	for _, m := range regexp.MustCompile(`(?m)^  ([a-z-]+)`).FindAllStringSubmatch(commands, -1) {
		inUsage = append(inUsage, m[1])
	}
	if got := strings.Join(inUsage, " "); got != completionCommands {
		t.Fatalf("usage lists %q, the scripts complete %q", got, completionCommands)
	}
	for _, name := range inUsage {
		if _, stderr, code := runCLI(t, "", name, "-h"); code != 0 || !strings.Contains(stderr, "usage: cupboard "+name) {
			t.Errorf("%s -h: code %d, stderr %q", name, code, stderr)
		}
	}

	for _, shell := range []string{"bash", "zsh", "powershell"} {
		stdout, stderr, code := runCLI(t, "", "completion", shell)
		if code != 0 || !strings.Contains(stdout, completionCommands) || !strings.Contains(stdout, "cupboard list --json") {
			t.Errorf("%s: code %d, stdout %q, stderr %q", shell, code, stdout, stderr)
		}
	}
	for _, args := range [][]string{{"completion"}, {"completion", "fish"}, {"completion", "bash", "zsh"}} {
		if stdout, stderr, code := runCLI(t, "", args...); code != 2 || stdout != "" || !strings.Contains(stderr, completionUsage) {
			t.Errorf("%v: code %d, stdout %q, stderr %q", args, code, stdout, stderr)
		}
	}
}

// The bash and zsh scripts read shelf names from the output of list --json with this pattern.
func TestCompletionReadsListJSON(t *testing.T) {
	setup(t)
	for _, name := range []string{"openai", "my-api-2"} {
		if _, stderr, code := runCLI(t, "sk-1", "add", name, "--stdin", "--upstream", "https://a.example"); code != 0 {
			t.Fatalf("add %s: code %d, stderr %q", name, code, stderr)
		}
	}
	stdout, _, _ := runCLI(t, "", "list", "--json")
	var got []string
	for _, m := range regexp.MustCompile(`(?m)^    "name": "([a-z0-9-]*)",`).FindAllStringSubmatch(stdout, -1) {
		got = append(got, m[1])
	}
	if strings.Join(got, " ") != "openai my-api-2" {
		t.Fatalf("names %q from:\n%s", got, stdout)
	}
}
