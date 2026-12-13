package launcher

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/The-Pulse-Engine/API-Cupboard/assets"
)

func TestInstallShortcut(t *testing.T) {
	dir := t.TempDir()
	old := shortcutDirs
	t.Cleanup(func() { shortcutDirs = old })
	shortcutDirs = "'" + dir + "'" // TempDir paths hold no single quote

	icon := filepath.Join(dir, "config", "cupboard.ico")
	made, err := InstallShortcut(icon)
	if err != nil {
		t.Fatal(err)
	}
	lnk := filepath.Join(dir, "API Cupboard.lnk")
	if strings.TrimSpace(made) != lnk {
		t.Fatalf("made %q, want %q", made, lnk)
	}
	if data, err := os.ReadFile(icon); err != nil || !bytes.Equal(data, assets.Icon) {
		t.Fatalf("icon not written: %v", err)
	}

	read := `$s = (New-Object -ComObject WScript.Shell).CreateShortcut($env:LNK); "$($s.TargetPath)|$($s.Arguments)|$($s.IconLocation)|$($s.WindowStyle)"`
	cmd := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command", read)
	cmd.Env = append(os.Environ(), "LNK="+lnk)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	target, rest, _ := strings.Cut(strings.TrimSpace(string(out)), "|")
	// The shortcut keeps the long form of a short (8.3) path, so compare the files.
	exe, _ := os.Executable()
	a, err1 := os.Stat(target)
	b, err2 := os.Stat(exe)
	if err1 != nil || err2 != nil || !os.SameFile(a, b) {
		t.Fatalf("shortcut target %q, want %q", target, exe)
	}
	// IconLocation reads back with the icon index, ",0".
	if want := "open --notify|" + icon + ",0|7"; !strings.EqualFold(rest, want) {
		t.Fatalf("shortcut %q, want %q", rest, want)
	}
}
