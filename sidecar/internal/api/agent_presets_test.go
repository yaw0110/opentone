package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	models "github.com/yaw0110/opentone/sidecar/internal/agent/catalog"
	"github.com/yaw0110/opentone/sidecar/internal/agent/discover"
)

// The model form's catalogue and local detection (O1c). The pinned order is the sidecar's
// (catalog.TopPinned), the cards carry no models, and one service's models are in id order with
// tool_call so the form can grey a model that cannot call tools.

func TestAgentPresetsOrderAndCards(t *testing.T) {
	e := newSetupEnv(t)
	code, m, raw := e.do(t, "GET", "/api/agent/presets", nil)
	if code != 200 {
		t.Fatalf("%d %s", code, raw)
	}
	pinned, others := listOf(m, "pinned"), listOf(m, "providers")
	if len(pinned) != len(models.TopPinned) {
		t.Fatalf("%d pinned cards, want %d", len(pinned), len(models.TopPinned))
	}
	for i, want := range models.TopPinned {
		p := pinned[i].(map[string]any)
		if p["id"] != want {
			t.Errorf("%d: %v, want %s", i, p["id"], want)
			continue
		}
		if api, _ := p["api"].(string); !strings.HasPrefix(api, "http") {
			t.Errorf("%s: no address %v", want, p["api"])
		}
		if doc, _ := p["doc"].(string); doc == "" {
			t.Errorf("%s: no document link (「去申请 Key」)", want)
		}
		if v, ok := p["models"]; ok && v != nil {
			t.Errorf("%s: a card carries its models; that is GET /api/agent/presets/%s", want, want)
		}
	}
	for i, o := range others {
		if i > 0 && others[i-1].(map[string]any)["id"].(string) > o.(map[string]any)["id"].(string) {
			t.Errorf("「更多」 is not in id order at %d", i)
		}
		if v, ok := o.(map[string]any)["models"]; ok && v != nil {
			t.Errorf("%v carries models", o.(map[string]any)["id"])
		}
	}
	if strings.Contains(raw, "sk-") {
		t.Error("a preset mentions a key")
	}
}

func TestAgentPresetModelsInOrder(t *testing.T) {
	e := newSetupEnv(t)
	code, m, raw := e.do(t, "GET", "/api/agent/presets/deepseek", nil)
	if code != 200 {
		t.Fatalf("%d %s", code, raw)
	}
	list := listOf(m, "models")
	if len(list) == 0 {
		t.Fatal("no models")
	}
	last := ""
	for _, it := range list {
		id, _ := it.(map[string]any)["id"].(string)
		if id == "" || id <= last {
			t.Fatalf("models are not in id order: %q after %q", id, last)
		}
		last = id
	}
	if code, _, _ := e.do(t, "GET", "/api/agent/presets/nope", nil); code != 404 {
		t.Fatalf("unknown service: %d", code)
	}
}

// detect asks the detector the server was started with, and an empty answer is an empty list.
func TestAgentDetect(t *testing.T) {
	e := newSetupEnv(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]string{{"id": "qwen3:8b"}}})
	}))
	defer srv.Close()
	e.srv.SetDiscover(discover.New(srv.URL + "/v1"))
	code, m, raw := e.do(t, "GET", "/api/agent/detect", nil)
	if code != 200 {
		t.Fatalf("%d %s", code, raw)
	}
	found := listOf(m, "found")
	if len(found) != 1 {
		t.Fatalf("found %v", found)
	}
	f := found[0].(map[string]any)
	if f["baseURL"] != srv.URL+"/v1" || f["name"] == "" || f["id"] == "" {
		t.Errorf("%v", f)
	}
	if ids, _ := f["models"].([]any); len(ids) != 1 || ids[0] != "qwen3:8b" {
		t.Errorf("models %v", f["models"])
	}
	// nothing listening: an empty list the form can read
	e.srv.SetDiscover(discover.New("http://127.0.0.1:1/v1"))
	_, m, raw = e.do(t, "GET", "/api/agent/detect", nil)
	if list := listOf(m, "found"); list == nil || len(list) != 0 {
		t.Fatalf("nothing found: %s", raw)
	}
}

// All of it is the app's alone: an external agent's restricted credential is refused, so is a wrong
// token. None of the routes is a tool.
func TestAgentModelFormIsAppOnly(t *testing.T) {
	e := newSetupEnv(t)
	e.srv.SetDiscover(discover.New("http://127.0.0.1:1/v1"))
	agentTok := e.srv.AgentToken()
	for _, c := range []struct{ method, path string }{
		{"GET", "/api/agent/presets"}, {"GET", "/api/agent/presets/deepseek"}, {"GET", "/api/agent/detect"},
	} {
		for _, tok := range []string{"", agentTok, "wrong"} {
			if code, _, _ := e.doAs(t, tok, c.method, c.path, nil); code != http.StatusUnauthorized {
				t.Errorf("%s %s with token %q: %d", c.method, c.path, tok, code)
			}
		}
	}
	for _, tl := range e.srv.toolReg.All() {
		if strings.Contains(tl.Name, "preset") || strings.Contains(tl.Name, "detect") {
			t.Fatalf("a tool reaches the model form: %s", tl.Name)
		}
	}
}
