package logsink

import (
	"bytes"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestRotationKeepsThreeFilesAndNeverSplitsALine(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "logs", "sidecar.log")
	r, err := NewRotator(path, 100, 3)
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 30; i++ {
		if _, err := fmt.Fprintf(r, "line %02d %s\n", i, strings.Repeat("x", 20)); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(filepath.Dir(path))
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if strings.Join(names, ",") != "sidecar.log,sidecar.log.1,sidecar.log.2" {
		t.Fatalf("files %v", names)
	}
	cur, old1, old2 := read(t, path), read(t, path+".1"), read(t, path+".2")
	// newest in the live file, then older ones, each whole lines only and never over the limit
	if !strings.Contains(cur, "line 30") || !strings.Contains(old1, "line 27") || strings.Contains(old1, "line 30") || !strings.Contains(old2, "line 24") {
		t.Fatalf("cur=%q old1=%q", cur, old1)
	}
	for _, c := range []string{cur, old1, old2} {
		if len(c) > 100 || !strings.HasSuffix(c, "\n") {
			t.Fatalf("file of %d bytes: %q", len(c), c)
		}
		for _, l := range strings.Split(strings.TrimSuffix(c, "\n"), "\n") {
			if !strings.HasPrefix(l, "line ") || !strings.HasSuffix(l, "xxxxxxxxxxxxxxxxxxxx") {
				t.Fatalf("split line %q", l)
			}
		}
	}
	// the oldest lines are the ones that went away
	if all := cur + old1 + old2; strings.Contains(all, "line 01 ") || strings.Contains(all, "line 21 ") {
		t.Fatalf("%q", all)
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", info.Mode())
	}
}

func TestRotatorAppendsToAnExistingFileAndCountsItsSize(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sidecar.log")
	if err := os.WriteFile(path, []byte(strings.Repeat("a", 90)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r, err := NewRotator(path, 100, 3)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	_, _ = r.Write([]byte("0123456789\n")) // 91+11 > 100: the old content moves aside first
	if read(t, path) != "0123456789\n" || !strings.HasPrefix(read(t, path+".1"), "aaaa") {
		t.Fatalf("%q / %q", read(t, path), read(t, path+".1"))
	}
}

func TestRedact(t *testing.T) {
	AddSecret("tok-9f8e7d6c5b4a")
	t.Cleanup(func() { mu.Lock(); secrets = nil; mu.Unlock() })
	for _, c := range []struct{ in, gone, keep string }{
		{"agent model: status 401 Authorization: Bearer sk-FAKEKEY0123456789abcdef", "FAKEKEY0123456789", "status 401"},
		{`header Authorization: Bearer abc.def-ghi_jkl123`, "abc.def-ghi_jkl123", "Bearer ***"},
		// a key masked by the provider first leaves its tail behind (H1f)
		{"upstream echoed Authorization: Bearer ***-echo-123456 and closed", "-echo-123456", "and closed"},
		{`{"auth":"Bearer ***-echo-123456","m":1}`, "echo-123456", `"m":1`},
		{"call (Authorization: Bearer ab*cd-efgh/ij=) failed", "efgh", "failed"},
		{"upstream said: Incorrect API key provided: sk-proj-AbCdEf123456", "AbCdEf123456", "Incorrect API key"},
		{"GET /api/x X-Token: s3cr3t-token-value ok", "s3cr3t-token-value", "GET /api/x"},
		{"x-token=abcdef123456 next", "abcdef123456", "next"},
		{"fetch http://127.0.0.1:1/stream?id=7&token=ZZZ-hidden-123&x=1", "ZZZ-hidden-123", "id=7"},
		{"fetch https://h/p?api_key=KKK111222&b=2", "KKK111222", "b=2"},
		{`config {"apiKey": "plain-key-123456", "model": "m"}`, "plain-key-123456", `"model": "m"`},
		{"the sidecar token is tok-9f8e7d6c5b4a here", "tok-9f8e7d6c5b4a", "the sidecar token is"},
	} {
		got := Redact(c.in)
		if strings.Contains(got, c.gone) || !strings.Contains(got, c.keep) {
			t.Errorf("Redact(%q) = %q (want %q gone, %q kept)", c.in, got, c.gone, c.keep)
		}
	}
	// ordinary text passes through unchanged
	for _, s := range []string{
		"agent: turn abc panic: runtime error", "usage prompt_tokens: 120 cached: 100",
		"ask-me-later task-force listening on http://127.0.0.1:5555", "tokens: 3, key lookup done",
	} {
		if got := Redact(s); got != s {
			t.Errorf("Redact(%q) = %q", s, got)
		}
	}
}

// The standard logger ends up in the file and on stderr, and neither carries a secret.
func TestSetupWritesBothPlacesScrubbed(t *testing.T) {
	dir := t.TempDir()
	var errOut bytes.Buffer
	flags := log.Flags()
	restore, err := setup(dir, &errOut)
	if err != nil {
		t.Fatal(err)
	}
	log.Printf("agent model: https://m.example/v1/chat/completions: status 401: key sk-EXAMPLEKEY-1234567890 rejected (Authorization: Bearer sk-EXAMPLEKEY-1234567890)")
	log.Printf("listening on http://127.0.0.1:4242")
	restore()
	if log.Flags() != flags {
		t.Fatal("flags changed")
	}
	file := read(t, filepath.Join(dir, "logs", FileName))
	for name, got := range map[string]string{"file": file, "stderr": errOut.String()} {
		if strings.Contains(got, "EXAMPLEKEY") {
			t.Fatalf("%s has the key: %q", name, got)
		}
		if !strings.Contains(got, "status 401") || !strings.Contains(got, "listening on http://127.0.0.1:4242") {
			t.Fatalf("%s lost the log: %q", name, got)
		}
	}
	// after restore the logger no longer writes to the file
	log.Printf("after restore")
	if strings.Contains(read(t, filepath.Join(dir, "logs", FileName)), "after restore") {
		t.Fatal("still writing after restore")
	}
}

func TestSetupWithoutAUsableDirStillLogsToStderr(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	var errOut bytes.Buffer
	restore, err := setup(filepath.Join(blocker, "sub"), &errOut) // a directory cannot be made under a file
	defer restore()
	if err == nil {
		t.Fatal("want an error")
	}
	log.Printf("hello Bearer sk-ABCDEFGH12345")
	if !strings.Contains(errOut.String(), "hello Bearer ***") || strings.Contains(errOut.String(), "ABCDEFGH") {
		t.Fatalf("%q", errOut.String())
	}
}
