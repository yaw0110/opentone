package util

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// SanitizeFilename replaces Windows-illegal path chars.
func SanitizeFilename(name string) string {
	illegal := []string{`\`, `/`, `:`, `*`, `?`, `"`, `<`, `>`, `|`}
	result := name
	for _, c := range illegal {
		result = strings.ReplaceAll(result, c, "_")
	}
	result = strings.TrimSpace(result)
	if result == "" {
		return "unknown"
	}
	return result
}

// BuildDownloadPath returns <dir>/<artist> - <name>.<ext>, adding (n) on collision.
func BuildDownloadPath(dir, artist, name, ext string) string {
	if artist == "" {
		artist = "Unknown"
	}
	if name == "" {
		name = "Unknown"
	}
	ext = strings.TrimPrefix(strings.TrimSpace(ext), ".")
	if ext == "" {
		ext = "mp3"
	}
	base := SanitizeFilename(fmt.Sprintf("%s - %s", artist, name))
	candidate := filepath.Join(dir, base+"."+ext)
	if _, err := os.Stat(candidate); os.IsNotExist(err) {
		return candidate
	}
	for i := 2; ; i++ {
		candidate = filepath.Join(dir, fmt.Sprintf("%s (%d).%s", base, i, ext))
		if _, err := os.Stat(candidate); os.IsNotExist(err) {
			return candidate
		}
	}
}
