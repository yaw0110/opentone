// Package logsink keeps the sidecar's log: the standard logger writes to stderr as before and to
// <data dir>/logs/sidecar.log, which is rotated by size. Everything is scrubbed of keys and tokens on
// the way out, so a log the user attaches to a bug report cannot leak one (H1e).
//
// It uses the standard library only.
package logsink

import (
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
)

const (
	// FileName is the log file inside <data dir>/logs.
	FileName = "sidecar.log"
	// MaxBytes is the size at which the log is rotated.
	MaxBytes = 5 << 20
	// Keep is how many files there are: sidecar.log (being written) and the older ones, .1 and .2.
	Keep = 3
)

// ---------- scrubbing ----------

var (
	mu      sync.Mutex
	secrets []string // exact values to hide (the sidecar's own token, ...)
)

// AddSecret hides every later occurrence of s in the log. Short values are ignored: they would
// scramble ordinary text.
func AddSecret(s string) {
	s = strings.TrimSpace(s)
	if len(s) < 6 {
		return
	}
	mu.Lock()
	defer mu.Unlock()
	for _, have := range secrets {
		if have == s {
			return
		}
	}
	secrets = append(secrets, s)
	sort.Slice(secrets, func(i, j int) bool { return len(secrets[i]) > len(secrets[j]) })
}

type rule struct {
	re   *regexp.Regexp
	repl string
}

var rules = []rule{
	// Authorization: Bearer <key>, and a bare "Bearer <key>". Everything up to whitespace, a quote, a
	// comma or a closing bracket is the key, "*" included: a provider may already have masked the key
	// to "***" and left the rest of it ("Bearer ***-echo-123456") behind.
	{regexp.MustCompile(`(?i)\bBearer\s+[^\s"',;)\]}>]{4,}`), "Bearer ***"},
	// OpenAI-style keys
	{regexp.MustCompile(`\bsk-[A-Za-z0-9_\-]{4,}`), "sk-***"},
	// X-Token: <token> (a header dump or a log line)
	{regexp.MustCompile(`(?i)(x-token["']?\s*[:=]\s*["']?)[^\s"',;&}]+`), "${1}***"},
	// Authorization: <anything> (a scheme that is not Bearer)
	{regexp.MustCompile(`(?i)(authorization["']?\s*[:=]\s*["']?)(?:basic|token|apikey)\s+[^\s"',;&}]+`), "${1}***"},
	// ?token=… &api_key=… in a URL
	{regexp.MustCompile(`(?i)([?&](?:token|access_token|api_?key|key|secret|password)=)[^&\s"']+`), "${1}***"},
	// "apiKey": "…", api_key=…, token: …
	{regexp.MustCompile(`(?i)\b(api[_-]?key|token|secret|password)(["']?\s*[:=]\s*["']?)[^\s"',;&}]+`), "${1}${2}***"},
}

// Redact returns s without keys and tokens.
func Redact(s string) string {
	mu.Lock()
	list := append([]string(nil), secrets...)
	mu.Unlock()
	for _, v := range list {
		s = strings.ReplaceAll(s, v, "***")
	}
	for _, r := range rules {
		s = r.re.ReplaceAllString(s, r.repl)
	}
	return s
}

// scrub wraps a writer so everything written to it is redacted first. The log package writes one
// line per call, so a secret is never split across two writes.
type scrub struct{ w io.Writer }

func (s scrub) Write(p []byte) (int, error) {
	if _, err := io.WriteString(s.w, Redact(string(p))); err != nil {
		return 0, err
	}
	return len(p), nil
}

// ---------- rotation ----------

// Rotator is a file that moves to .1, .2 … when it would grow past Max. Keep files in all.
type Rotator struct {
	path string
	max  int64
	keep int

	mu   sync.Mutex
	f    *os.File
	size int64
}

// NewRotator opens path for appending (creating its directory, mode 0700, and the file, 0600).
func NewRotator(path string, maxBytes int64, keep int) (*Rotator, error) {
	if maxBytes <= 0 || keep < 1 {
		return nil, fmt.Errorf("logsink: bad rotation settings")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	r := &Rotator{path: path, max: maxBytes, keep: keep}
	if err := r.open(); err != nil {
		return nil, err
	}
	return r, nil
}

func (r *Rotator) open() error {
	f, err := os.OpenFile(r.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return err
	}
	r.f, r.size = f, st.Size()
	return nil
}

// rotate moves sidecar.log → .1 → .2 …; the oldest is overwritten (a rename replaces its target),
// so nothing is ever deleted.
func (r *Rotator) rotate() error {
	if err := r.f.Close(); err != nil {
		return err
	}
	r.f = nil
	for i := r.keep - 1; i >= 1; i-- {
		from := r.path
		if i > 1 {
			from = fmt.Sprintf("%s.%d", r.path, i-1)
		}
		if err := os.Rename(from, fmt.Sprintf("%s.%d", r.path, i)); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	if r.keep == 1 {
		if err := os.Truncate(r.path, 0); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return r.open()
}

// Write appends p; a line is never split between two files.
func (r *Rotator) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.f == nil {
		if err := r.open(); err != nil {
			return 0, err
		}
	}
	if r.size > 0 && r.size+int64(len(p)) > r.max {
		if err := r.rotate(); err != nil {
			return 0, err
		}
	}
	n, err := r.f.Write(p)
	r.size += int64(n)
	return n, err
}

// Close closes the current file.
func (r *Rotator) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.f == nil {
		return nil
	}
	err := r.f.Close()
	r.f = nil
	return err
}

// ---------- the standard logger ----------

// Setup points the standard logger at stderr and <dataDir>/logs/sidecar.log, both scrubbed, and
// returns what undoes it (the logger goes back to plain stderr). When the file cannot be opened the
// logger still goes to stderr, scrubbed, and the error is returned.
func Setup(dataDir string) (restore func(), err error) {
	return setup(dataDir, os.Stderr)
}

func setup(dataDir string, stderr io.Writer) (func(), error) {
	prev := log.Writer()
	var rot *Rotator
	var err error
	out := io.Writer(scrub{stderr})
	if strings.TrimSpace(dataDir) != "" {
		rot, err = NewRotator(filepath.Join(dataDir, "logs", FileName), MaxBytes, Keep)
		if err == nil {
			out = io.MultiWriter(scrub{stderr}, scrub{rot})
		}
	}
	log.SetOutput(out)
	return func() {
		log.SetOutput(prev)
		if rot != nil {
			_ = rot.Close()
		}
	}, err
}
