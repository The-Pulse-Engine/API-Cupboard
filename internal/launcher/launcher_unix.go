//go:build unix

package launcher

import (
	"os/exec"
	"syscall"
)

// detached starts cupboard serve in its own session, so closing the terminal that ran
// cupboard open does not stop it.
var detached = &syscall.SysProcAttr{Setsid: true}

func browserCommand(link string) *exec.Cmd {
	return exec.Command("xdg-open", link)
}
