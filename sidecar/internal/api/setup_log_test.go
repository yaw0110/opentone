package api

import (
	"bytes"
	"encoding/base64"
	"log"
	"strings"
	"sync"
	"testing"
)

// captureLog collects what the sidecar logs while f runs. The logger is process wide, so the test that
// uses it runs alone (t.Setenv-like serialisation: package tests here do not run in parallel).
func captureLog(t *testing.T, f func()) string {
	t.Helper()
	var buf lockedBuffer
	old := log.Writer()
	log.SetOutput(&buf)
	defer log.SetOutput(old)
	f()
	return buf.String()
}

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// Nothing in the log is a request body: not the key of an import, not the file's content. What is
// logged is the count and who confirmed it.
func TestSetupLogsNoRequestBody(t *testing.T) {
	const key = "sk-log-must-not-hold-this-0123456789"
	const marker = "marker-in-the-file-content"
	e := newSetupEnv(t)
	var inspect map[string]any
	out := captureLog(t, func() {
		inspect = e.inspect(t, map[string]any{"text": "DEEPSEEK_API_KEY=" + key + "\n", "filename": ".env"})
		if code, _, raw := e.do(t, "POST", "/api/setup/apply", map[string]any{"stageId": inspect["stageId"],
			"models": []map[string]any{{"index": 0, "model": "deepseek-chat"}}}); code != 200 {
			t.Fatalf("%d %s", code, raw)
		}
		// a plugin with a key-looking line in it, over every way in
		zip := setupZip(t, map[string]string{"a.js": setupPluginSrc("logged"), ".env": "OPENAI_API_KEY=" + key + "\n"})
		for _, body := range []map[string]any{
			{"text": setupPluginSrc("logged") + "\n// " + marker + " OPENAI_API_KEY=" + key + "\n"},
			{"data": base64.StdEncoding.EncodeToString(zip), "filename": "b.zip"},
		} {
			code, m, raw := e.do(t, "POST", "/api/setup/inspect", body)
			if code != 200 {
				t.Errorf("%d %s", code, raw)
				continue
			}
			e.do(t, "POST", "/api/setup/apply", map[string]any{"stageId": m["stageId"], "plugins": stageIDs(m)})
		}
	})
	if strings.Contains(out, key) || strings.Contains(out, marker) {
		t.Fatalf("the log holds the request body:\n%s", out)
	}
	// …and it does say what happened, without the values
	if !strings.Contains(out, "imported") || !strings.Contains(out, "inspected") {
		t.Fatalf("the log has no record of the import:\n%s", out)
	}
	if strings.Contains(out, "sk-") {
		t.Fatalf("a key shape in the log:\n%s", out)
	}
}

// A failed item says why in the log too, so "one of three failed" can be followed up; the reason never
// carries the key that was in the import.
func TestSetupLogsWhyAnItemFailed(t *testing.T) {
	const key = "sk-log-reason-0123456789"
	e := newSetupEnv(t)
	out := captureLog(t, func() {
		// a name typed for a service whose input had none: an http address off this machine is refused by
		// checkService when it is saved, and the log says so (the key is never printed either way)
		m := e.inspect(t, map[string]any{"text": `[{"baseURL":"http://127.0.0.1:9/v1","apiKey":"` + key + `"}]`})
		if code, _, raw := e.do(t, "POST", "/api/setup/apply", map[string]any{"stageId": m["stageId"],
			"models": []map[string]any{{"index": 0}}}); code != 200 {
			t.Fatalf("%d %s", code, raw)
		}
	})
	if !strings.Contains(out, "model #1:") || !strings.Contains(out, "请填写接口地址和模型名") {
		t.Fatalf("the log does not say why the model failed:\n%s", out)
	}
	if strings.Contains(out, key) || strings.Contains(out, "sk-") {
		t.Fatalf("the log holds the key:\n%s", out)
	}
}
