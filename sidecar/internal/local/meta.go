package local

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/dhowden/tag"
	"golang.org/x/text/encoding/simplifiedchinese"
)

// Meta is what a scan learns about one file.
type Meta struct {
	Title, Artist, Album string
	Duration             int
	HasCover             bool
	Format               string // what the bytes say (an MP4 named .aac is m4a): decides playback
}

func extOf(path string) string {
	return strings.ToLower(strings.TrimPrefix(filepath.Ext(path), "."))
}

// ReadMeta reads tags and duration. Files without a title tag are named from the file name,
// which for OpenTone's own downloads is 「歌手 - 歌名」.
func ReadMeta(path string) (Meta, error) {
	f, err := os.Open(path)
	if err != nil {
		return Meta{}, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return Meta{}, err
	}
	var m Meta
	if md, err := tag.ReadFrom(f); err == nil {
		m.Title = clean(md.Title())
		m.Artist = clean(md.Artist())
		if m.Artist == "" {
			m.Artist = clean(md.AlbumArtist())
		}
		m.Album = clean(md.Album())
		if p := md.Picture(); p != nil && len(p.Data) > 0 {
			m.HasCover = true
		}
	}
	if m.Title == "" {
		artist, title := FromFilename(filepath.Base(path))
		m.Title = title
		if m.Artist == "" {
			m.Artist = artist
		}
	}
	m.Format = Sniff(f, extOf(path))
	m.Duration = Duration(f, st.Size(), m.Format)
	if !m.HasCover {
		m.HasCover = folderCover(filepath.Dir(path)) != ""
	}
	return m, nil
}

func clean(s string) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\x00", ""))
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "")
	}
	if len(s) > 512 {
		s = s[:512]
	}
	return s
}

var trackNo = regexp.MustCompile(`^\d{1,3}\s*[.\-_、]\s*`)

// FromFilename splits 「歌手 - 歌名.ext」 (a leading track number is dropped); anything else is all title.
func FromFilename(base string) (artist, title string) {
	name := strings.TrimSuffix(base, filepath.Ext(base))
	name = strings.TrimSpace(trackNo.ReplaceAllString(name, ""))
	if a, t, ok := strings.Cut(name, " - "); ok && strings.TrimSpace(a) != "" && strings.TrimSpace(t) != "" {
		return strings.TrimSpace(a), strings.TrimSpace(t)
	}
	if name == "" {
		name = base
	}
	return "", name
}

var coverNames = []string{"cover.jpg", "cover.png", "folder.jpg", "folder.png", "front.jpg", "front.png", "Cover.jpg", "Folder.jpg", "AlbumArt.jpg"}

func folderCover(dir string) string {
	for _, n := range coverNames {
		p := filepath.Join(dir, n)
		if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() && st.Size() > 0 && st.Size() <= maxCoverBytes {
			return p
		}
	}
	return ""
}

const maxCoverBytes = 8 << 20

// ErrNoCover means the file has no embedded picture and its folder no cover image.
var ErrNoCover = errors.New("no cover")

// Cover returns the embedded picture, else the folder's cover image, with its MIME type.
func Cover(path string) ([]byte, string, error) {
	if f, err := os.Open(path); err == nil {
		md, err := tag.ReadFrom(f)
		f.Close()
		if err == nil {
			if p := md.Picture(); p != nil && len(p.Data) > 0 && len(p.Data) <= maxCoverBytes {
				return p.Data, imageMIME(p.Data, p.MIMEType), nil
			}
		}
	}
	if p := folderCover(filepath.Dir(path)); p != "" {
		b, err := os.ReadFile(p)
		if err == nil {
			return b, imageMIME(b, ""), nil
		}
	}
	return nil, "", ErrNoCover
}

func imageMIME(b []byte, declared string) string {
	switch {
	case bytes.HasPrefix(b, []byte("\x89PNG")):
		return "image/png"
	case bytes.HasPrefix(b, []byte("\xff\xd8")):
		return "image/jpeg"
	case bytes.HasPrefix(b, []byte("GIF8")):
		return "image/gif"
	case len(b) > 12 && string(b[8:12]) == "WEBP":
		return "image/webp"
	}
	if strings.HasPrefix(declared, "image/") {
		return declared
	}
	return "application/octet-stream"
}

// LyricsFile is the .lrc next to the audio file with the same base name, or "".
func LyricsFile(path string) string {
	p := strings.TrimSuffix(path, filepath.Ext(path)) + ".lrc"
	if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() && st.Size() > 0 && st.Size() <= 1<<20 {
		return p
	}
	return ""
}

// Lyrics reads lrcFile (UTF-8, or GB18030 as Chinese .lrc files often are), else the embedded lyrics.
func Lyrics(path, lrcFile string) string {
	if lrcFile != "" {
		if b, err := os.ReadFile(lrcFile); err == nil {
			b = bytes.TrimPrefix(b, []byte("\xef\xbb\xbf"))
			if !utf8.Valid(b) {
				if d, err := simplifiedchinese.GB18030.NewDecoder().Bytes(b); err == nil {
					b = d
				}
			}
			if s := strings.TrimSpace(strings.ReplaceAll(string(b), "\r\n", "\n")); s != "" {
				return s
			}
		}
	}
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	if md, err := tag.ReadFrom(f); err == nil {
		return strings.TrimSpace(strings.NewReplacer("\r\n", "\n", "\x00", "").Replace(md.Lyrics()))
	}
	return ""
}
