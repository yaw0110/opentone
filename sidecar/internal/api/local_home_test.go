package api

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/yaw0110/opentone/sidecar/internal/config"
)

// The welcome guide offers ~/Music only when it exists, and never on Android (the shell sets the
// public music dir there; the whole-device library is not read). Looking must not create it.
func TestHomeMusicDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	config.SetPublicMusicDir("")
	t.Cleanup(func() { config.SetPublicMusicDir("") })
	if got := homeMusicDir(); got != "" {
		t.Fatalf("a missing ~/Music is offered: %q", got)
	}
	dir := filepath.Join(home, "Music")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := homeMusicDir(); got != dir {
		t.Fatalf("got %q want %q", got, dir)
	}
	config.SetPublicMusicDir(filepath.Join(home, "sdcard", "Music"))
	if got := homeMusicDir(); got != "" {
		t.Fatalf("Android offers the home folder: %q", got)
	}
}
