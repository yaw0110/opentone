package util

import (
	"net/url"
	"path"
	"strings"
)

// NormalizeExt lowercases a media extension and maps common aliases (e.g. m4s → m4a).
func NormalizeExt(ext string) string {
	ext = strings.ToLower(strings.TrimSpace(ext))
	ext = strings.TrimPrefix(ext, ".")
	switch ext {
	case "mpeg":
		return "mp3"
	case "mp4", "m4s":
		return "m4a"
	default:
		return ext
	}
}

// ExtFromURL infers a file extension from a media URL path (ignores query).
func ExtFromURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Path == "" {
		raw = strings.SplitN(raw, "?", 2)[0]
		return NormalizeExt(strings.TrimPrefix(path.Ext(raw), "."))
	}
	return NormalizeExt(strings.TrimPrefix(path.Ext(u.Path), "."))
}

// ResolveExt prefers claimed ext, then URL path.
func ResolveExt(claimed, mediaURL string) string {
	if e := NormalizeExt(claimed); e != "" {
		return e
	}
	return ExtFromURL(mediaURL)
}
