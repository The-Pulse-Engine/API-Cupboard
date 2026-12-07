package launcher

import (
	"os/exec"
	"syscall"
)

// createNoWindow is CREATE_NO_WINDOW. The syscall package does not define it.
const createNoWindow = 0x08000000

// detached starts cupboard serve with no console window, in its own process group,
// so Ctrl+C in the terminal that ran cupboard open does not stop it.
var detached = &syscall.SysProcAttr{CreationFlags: createNoWindow | syscall.CREATE_NEW_PROCESS_GROUP}

func browserCommand(link string) *exec.Cmd {
	return exec.Command("rundll32", "url.dll,FileProtocolHandler", link)
}
