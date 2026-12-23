//go:build unix

package launcher

import (
	"os/exec"
	"testing"
	"time"
)

func TestStartBrowser(t *testing.T) {
	old := browserWait
	t.Cleanup(func() { browserWait = old })

	browserWait = 10 * time.Second
	if err := startBrowser(exec.Command("sh", "-c", "exit 3")); err == nil {
		t.Error("a browser command that failed was reported as opened")
	}
	if err := startBrowser(exec.Command("true")); err != nil {
		t.Errorf("a browser command that worked: %v", err)
	}
	browserWait = 50 * time.Millisecond
	if err := startBrowser(exec.Command("sleep", "2")); err != nil {
		t.Errorf("a browser command that keeps running: %v", err)
	}
}
