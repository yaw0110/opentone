package boot

import (
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yaw0110/opentone/sidecar/internal/config"
)

func TestStopWhenNotStarted(t *testing.T) {
	if err := Stop(); err != nil {
		t.Fatal(err)
	}
}

func TestStartTwiceRestart(t *testing.T) {
	root := t.TempDir()
	t.Cleanup(func() { _ = Stop() })

	r1, err := Start(Options{Port: 0, RootDir: root, Token: "first"})
	if err != nil {
		t.Fatal(err)
	}
	r2, err := Start(Options{Port: 0, RootDir: root, Token: "second"})
	if err != nil {
		t.Fatal(err)
	}
	if r2.Token != "second" {
		t.Fatalf("token %q", r2.Token)
	}
	client := &http.Client{Timeout: 2 * time.Second}
	res, err := client.Get(r2.URL + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatalf("status %d", res.StatusCode)
	}
	req, _ := http.NewRequest(http.MethodGet, r2.URL+"/api/platforms", nil)
	req.Header.Set("X-Token", "first")
	res, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("old token on restarted server: status %d", res.StatusCode)
	}
	req.Header.Set("X-Token", "second")
	res, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatalf("new token: status %d", res.StatusCode)
	}
	_ = r1.URL
}

func TestStartStopRootDir(t *testing.T) {
	root := t.TempDir()
	t.Cleanup(func() { _ = Stop() })
	ready, err := Start(Options{Port: 0, RootDir: root})
	if err != nil {
		t.Fatal(err)
	}
	if ready.URL == "" || ready.Token == "" {
		t.Fatalf("%+v", ready)
	}
	req, _ := http.NewRequest(http.MethodGet, ready.URL+"/healthz", nil)
	client := &http.Client{Timeout: 2 * time.Second}
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatalf("status %d", res.StatusCode)
	}
	if st, err := os.Stat(filepath.Join(root, "data")); err != nil || !st.IsDir() {
		t.Fatalf("data dir: %v", err)
	}
	if err := Stop(); err != nil {
		t.Fatal(err)
	}
	if config.RootDir() != "" {
		t.Fatalf("RootDir after Stop: %q", config.RootDir())
	}
}

func TestRootDirDownloadDefaultViaBoot(t *testing.T) {
	root := t.TempDir()
	t.Cleanup(func() { _ = Stop() })
	_, err := Start(Options{Port: 0, RootDir: root})
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(root, "downloads")
	if config.DefaultDownloadDir() != want {
		t.Fatalf("download dir %q want %q", config.DefaultDownloadDir(), want)
	}
	cfgPath := filepath.Join(root, "config.toml")
	s, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if s.Get().DownloadDir != want {
		t.Fatalf("loaded downloadDir %q want %q", s.Get().DownloadDir, want)
	}
}

func TestRootDirDatabaseStaysInData(t *testing.T) {
	root := t.TempDir()
	t.Cleanup(func() { _ = Stop() })
	if _, err := Start(Options{Port: 0, RootDir: root, Token: "t"}); err != nil {
		t.Fatal(err)
	}
	if err := Stop(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "data", "opentone.db")); err != nil {
		t.Fatalf("mobile db should stay in the data dir: %v", err)
	}
}

// H1e: the sidecar's log goes to <data dir>/logs/sidecar.log, without the token it runs with.
func TestStartWritesTheLogFileWithoutTheToken(t *testing.T) {
	root := t.TempDir()
	t.Cleanup(func() { _ = Stop() })
	if _, err := Start(Options{Port: 0, RootDir: root, Token: "tok-very-secret-1234"}); err != nil {
		t.Fatal(err)
	}
	log.Printf("listening; the token is tok-very-secret-1234 (and X-Token: tok-very-secret-1234)")
	log.Printf("agent model: status 401: Authorization: Bearer sk-NOTAREALKEY0123456")
	if err := Stop(); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(root, "data", "logs", "sidecar.log"))
	if err != nil {
		t.Fatal(err)
	}
	got := string(b)
	if !strings.Contains(got, "listening; the token is ***") || !strings.Contains(got, "status 401") {
		t.Fatalf("log file: %q", got)
	}
	if strings.Contains(got, "very-secret") || strings.Contains(got, "NOTAREALKEY") {
		t.Fatalf("log file has a secret: %q", got)
	}
}
