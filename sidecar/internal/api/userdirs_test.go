package api

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yaw0110/opentone/sidecar/internal/config"
)

// setupUserDirs keeps what a test may write out of the real ~/Music: when a test
// points HOME at a temp dir, it creates the folders config.toml's default
// download directory is resolved into (macOS: ~/Music/OpenTone). Without this a
// download test that only sets HOME would write into the user's own music folder.
func setupUserDirs(t *testing.T, home string) {
	t.Helper()
	for _, p := range []string{config.DefaultConfigPath(), config.DefaultDownloadDir()} {
		if !strings.HasPrefix(p, home) {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
	}
}
