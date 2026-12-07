package launcher

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"

	"github.com/The-Pulse-Engine/API-Cupboard/assets"
)

// createNoWindow is CREATE_NO_WINDOW. The syscall package does not define it.
const createNoWindow = 0x08000000

// detached starts cupboard serve with no console window, in its own process group,
// so Ctrl+C in the terminal that ran cupboard open does not stop it.
var detached = &syscall.SysProcAttr{CreationFlags: createNoWindow | syscall.CREATE_NEW_PROCESS_GROUP}

func browserCommand(link string) *exec.Cmd {
	return exec.Command("rundll32", "url.dll,FileProtocolHandler", link)
}

// InstallShortcut writes the icon to iconPath and makes an "API Cupboard" shortcut on
// the desktop and in the Start menu. The shortcut runs cupboard open in a minimized
// window. It returns the paths of the shortcuts.
func InstallShortcut(iconPath string) (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(iconPath), 0o700); err != nil {
		return "", err
	}
	if err := os.WriteFile(iconPath, assets.Icon, 0o644); err != nil {
		return "", err
	}
	// Go has no API for shortcuts, so PowerShell makes them. The paths go in env vars, not in the script, so no quoting is needed.
	cmd := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command", fmt.Sprintf(shortcutScript, shortcutDirs))
	cmd.Env = append(os.Environ(), "CUPBOARD_EXE="+exe, "CUPBOARD_ICON="+iconPath)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("PowerShell could not make the shortcuts: %v: %s", err, out)
	}
	return string(out), nil
}

// shortcutDirs is a PowerShell list of the folders that get a shortcut. Tests replace it.
var shortcutDirs = "[Environment]::GetFolderPath('Desktop'), [Environment]::GetFolderPath('Programs')"

const shortcutScript = `$ErrorActionPreference = 'Stop'
$shell = New-Object -ComObject WScript.Shell
foreach ($dir in %s) {
	$path = Join-Path $dir 'API Cupboard.lnk'
	$s = $shell.CreateShortcut($path)
	$s.TargetPath = $env:CUPBOARD_EXE
	$s.Arguments = 'open --notify'
	$s.IconLocation = $env:CUPBOARD_ICON
	$s.WindowStyle = 7
	$s.Description = 'Open the API Cupboard UI'
	$s.Save()
	$path
}`
