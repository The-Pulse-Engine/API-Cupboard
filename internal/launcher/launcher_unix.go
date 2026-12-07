//go:build unix

package launcher

import (
	"errors"
	"os/exec"
	"syscall"
)

// detached starts cupboard serve in its own session, so closing the terminal that ran
// cupboard open does not stop it.
var detached = &syscall.SysProcAttr{Setsid: true}

func browserCommand(link string) *exec.Cmd {
	return exec.Command("xdg-open", link)
}

// InstallShortcut is for Windows. Linux uses assets/api-cupboard.desktop.
func InstallShortcut(iconPath string) (string, error) {
	return "", errors.New("install-shortcut is for Windows; on Linux, copy assets/api-cupboard.desktop as the README shows")
}
