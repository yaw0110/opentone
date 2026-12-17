package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yaw0110/opentone/sidecar/internal/netguard"
)

// POST /api/agent/models: the model names a service lists, for the import confirmation's model-name
// picker (a service that came without a model name). The key never leaves the sidecar: it comes from
// a staged import, a saved service or the request body, and the response only carries the names.

// modelsReq calls POST /api/agent/models on the test server.
func modelsReq(t *testing.T, e *setupEnv, body map[string]any) (int, map[string]any, string) {
	t.Helper()
	return e.do(t, "POST", "/api/agent/models", body)
}

// modelsOf is the names in a listing answer.
func modelsOf(m map[string]any) []string {
	out := make([]string, 0)
	for _, x := range listOf(m, "models") {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// loopbackAllowed lets these tests use a service on 127.0.0.1 (the fake ones are): the listing sends a
// key and follows the same outgoing rules as a plugin's request (netguard), which refuse this machine.
func loopbackAllowed(t *testing.T) {
	t.Helper()
	netguard.SetAllowLoopback(true)
	t.Cleanup(func() { netguard.SetAllowLoopback(false) })
}

// listServer answers GET /v1/models with body (and records what it was asked). The names come from the
// usual shapes — {"data":[…]} (OpenAI), {"models":[…]} (a few gateways) or a bare array — deduplicated
// and bounded.
func listServer(t *testing.T, status int, body string) (*httptest.Server, *string, *string) {
	t.Helper()
	var path, auth string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path, auth = r.URL.Path, r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(up.Close)
	return up, &path, &auth
}

// The three sources of a key, and the names they come back with.
func TestAgentModelsSources(t *testing.T) {
	loopbackAllowed(t)
	e := newSetupEnv(t)
	up, path, auth := listServer(t, 200, `{"object":"list","data":[{"id":"qwen3-max"},{"id":"qwen3"},{"id":"qwen3"},{"id":""}]}`)

	// a staged import: the key it brought
	m := e.inspect(t, map[string]any{"text": `[{"baseURL":"` + up.URL + `/v1","apiKey":"sk-staged-list","model":""}]`})
	code, res, raw := modelsReq(t, e, map[string]any{"stageId": m["stageId"], "index": 0})
	if code != 200 || strings.Join(modelsOf(res), ",") != "qwen3-max,qwen3" {
		t.Fatalf("staged: %d %s", code, raw)
	}
	if *path != "/v1/models" || *auth != "Bearer sk-staged-list" {
		t.Fatalf("asked %q with %q", *path, *auth)
	}
	if strings.Contains(raw, "sk-staged-list") {
		t.Fatalf("the response holds the key: %s", raw)
	}
	if _, ok := e.srv.setupStages.Peek(m["stageId"].(string)); !ok {
		t.Fatal("listing the names used the import up")
	}

	// a saved service: its stored key
	if code, _, raw := e.do(t, "POST", "/api/agent/services", map[string]any{
		"baseURL": up.URL + "/v1", "model": "m", "apiKey": "sk-saved-list", "activate": false}); code != 200 {
		t.Fatalf("%d %s", code, raw)
	}
	cfg := e.srv.agent.Config().Get()
	id := cfg.Services[0].ID
	*auth = ""
	code, res, raw = modelsReq(t, e, map[string]any{"serviceId": id})
	if code != 200 || len(modelsOf(res)) != 2 {
		t.Fatalf("saved: %d %s", code, raw)
	}
	if *auth != "Bearer sk-saved-list" {
		t.Fatalf("the saved key was not used: %q", *auth)
	}
	if strings.Contains(raw, "sk-saved-list") {
		t.Fatalf("the response holds the key: %s", raw)
	}

	// a baseURL and a key in the body (the model form, O1c)
	*auth = ""
	code, res, raw = modelsReq(t, e, map[string]any{"baseURL": up.URL + "/v1", "apiKey": "sk-body-list"})
	if code != 200 || len(modelsOf(res)) != 2 || *auth != "Bearer sk-body-list" {
		t.Fatalf("body: %d %s %q", code, raw, *auth)
	}
	if strings.Contains(raw, "sk-body-list") {
		t.Fatalf("the response holds the key: %s", raw)
	}

	// a local service needs no key
	*auth = ""
	if code, _, raw := modelsReq(t, e, map[string]any{"baseURL": up.URL + "/v1"}); code != 200 || *auth != "" {
		t.Fatalf("no key: %d %s %q", code, raw, *auth)
	}

	// the model form's other shapes: the openai shape, the models shape, a bare array
	for _, body := range []string{`{"models":[{"name":"a"},{"id":"b"}]}`, `["x","y",{"id":"z"}]`} {
		up2, _, _ := listServer(t, 200, body)
		t.Cleanup(up2.Close)
		code, res, raw := modelsReq(t, e, map[string]any{"baseURL": up2.URL + "/v1", "apiKey": "k"})
		if code != 200 || len(modelsOf(res)) == 0 {
			t.Fatalf("%s: %d %s", body, code, raw)
		}
	}
}

// What the service says when it refuses goes back as the model client's own error code.
func TestAgentModelsErrors(t *testing.T) {
	loopbackAllowed(t)
	e := newSetupEnv(t)

	up, _, _ := listServer(t, 401, `{"error":{"message":"bad key"}}`)
	code, res, raw := modelsReq(t, e, map[string]any{"baseURL": up.URL + "/v1", "apiKey": "sk-wrong"})
	if code != 200 || res["ok"] != false {
		t.Fatalf("%d %s", code, raw)
	}
	if errObj, _ := res["error"].(map[string]any); errObj["code"] != "model_auth" || !strings.Contains(raw, "Key") {
		t.Fatalf("a wrong key should say so: %s", raw)
	}
	if strings.Contains(raw, "sk-wrong") {
		t.Fatalf("the response holds the key: %s", raw)
	}

	up5, _, _ := listServer(t, 500, `oops`)
	if code, res, raw := modelsReq(t, e, map[string]any{"baseURL": up5.URL + "/v1"}); code != 200 || res["ok"] != false {
		t.Fatalf("%d %s", code, raw)
	}

	// not JSON, or no names in it: a readable reason, not an empty list
	upJunk, _, _ := listServer(t, 200, `<html>nope</html>`)
	code, res, raw = modelsReq(t, e, map[string]any{"baseURL": upJunk.URL + "/v1"})
	if code != 200 || res["ok"] != false {
		t.Fatalf("%d %s", code, raw)
	}
	if errObj, _ := res["error"].(map[string]any); !strings.Contains(strings.ToLower(errObj["message"].(string)), "模型") {
		t.Fatalf("the reason should say the list could not be read: %s", raw)
	}

	// nothing to ask: no address, an address that is not allowed, a stage that is gone
	for name, body := range map[string]map[string]any{
		"nothing":    {},
		"http":       {"baseURL": "http://example.com/v1", "apiKey": "k"},
		"bad":        {"baseURL": "ftp://example.com"},
		"gone":       {"stageId": "nope", "index": 0},
		"no service": {"serviceId": "nope"},
		"index":      {"stageId": "x", "index": 9},
	} {
		code, res, raw := modelsReq(t, e, body)
		if code != 400 || res["ok"] != false {
			t.Errorf("%s: %d %s", name, code, raw)
		}
	}
}

// Only the main token: an external agent's restricted credential cannot list models (the key would be
// read on its behalf), and neither can a wrong token.
func TestAgentModelsNeedsTheMainToken(t *testing.T) {
	e := newSetupEnv(t)
	for _, tok := range []string{"", "wrong"} {
		if code, _, raw := e.doAs(t, tok, "POST", "/api/agent/models", map[string]any{"baseURL": "https://x.example.com"}); code != 401 {
			t.Fatalf("token %q: %d %s", tok, code, raw)
		}
	}
}

// A service that never answers ends the request with a readable reason (the confirmation then lets the
// user type the name): the call has a deadline of its own.
func TestAgentModelsTimeout(t *testing.T) {
	loopbackAllowed(t)
	e := newSetupEnv(t)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	t.Cleanup(up.Close)
	prev := agentModelsTimeout
	agentModelsTimeout = 150 * time.Millisecond
	t.Cleanup(func() { agentModelsTimeout = prev })
	start := time.Now()
	code, res, raw := modelsReq(t, e, map[string]any{"baseURL": up.URL + "/v1"})
	if code != 200 || res["ok"] != false {
		t.Fatalf("%d %s", code, raw)
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Fatalf("a silent service took %v", took)
	}
}

// The names are a plain string array in JSON (the frontend's StageModelsResult).
func TestAgentModelsShape(t *testing.T) {
	loopbackAllowed(t)
	e := newSetupEnv(t)
	up, _, _ := listServer(t, 200, `{"data":[{"id":"a"}]}`)
	code, _, raw := modelsReq(t, e, map[string]any{"baseURL": up.URL + "/v1"})
	if code != 200 {
		t.Fatalf("%d %s", code, raw)
	}
	var body struct {
		OK     bool     `json:"ok"`
		Models []string `json:"models"`
	}
	if err := json.Unmarshal([]byte(raw), &body); err != nil || !body.OK || len(body.Models) != 1 || body.Models[0] != "a" {
		t.Fatalf("%s", raw)
	}
}

// What a service's own answer is logged with is scrubbed: a key echoed back in an error body, or an
// address that carries one in its query, never reaches the log.
func TestAgentModelsLogsNoKey(t *testing.T) {
	e := newSetupEnv(t)
	const key = "sk-echoed-by-the-service-0123456789"
	up, _, _ := listServer(t, 401, `{"error":{"message":"incorrect api key provided: `+key+`"}}`)
	out := captureLog(t, func() {
		modelsReq(t, e, map[string]any{"baseURL": up.URL + "/v1", "apiKey": key})
		modelsReq(t, e, map[string]any{"baseURL": "http://127.0.0.1:9/v1?api_key=" + key})
	})
	if !strings.Contains(out, "agent models") {
		t.Fatalf("nothing was logged:\n%s", out)
	}
	if strings.Contains(out, key) || strings.Contains(out, "sk-echo") {
		t.Fatalf("the log holds the key:\n%s", out)
	}
}

// A copy that brought no model name can only be matched to a saved service once its name is chosen in
// the confirmation: the listing says which saved service that name would update. The import is not used
// up, and the answer carries no key.
func TestAgentModelsSaysWhichServiceANameWouldUpdate(t *testing.T) {
	loopbackAllowed(t)
	e := newSetupEnv(t)
	up, _, _ := listServer(t, 200, `{"data":[{"id":"m-1"}]}`)
	if code, _, raw := e.do(t, "POST", "/api/agent/services", map[string]any{
		"baseURL": up.URL + "/v1", "model": "m-1", "apiKey": "sk-saved-dup", "activate": true}); code != 200 {
		t.Fatalf("%d %s", code, raw)
	}
	saved := e.srv.agent.Config().Get().Services[0].ID
	m := e.inspect(t, map[string]any{"text": `[{"baseURL":"` + up.URL + `/v1","apiKey":"sk-new-dup"}]`})
	if models := listOf(m, "models"); len(models) != 1 || models[0].(map[string]any)["duplicateOf"] != nil {
		t.Fatalf("a copy with no name cannot be matched yet: %v", models)
	}
	stageID := m["stageId"].(string)

	code, res, raw := modelsReq(t, e, map[string]any{"stageId": stageID, "index": 0, "model": "m-1"})
	if code != 200 || res["ok"] != true || res["duplicateOf"] != saved {
		t.Fatalf("%d %s", code, raw)
	}
	if strings.Contains(raw, "sk-") {
		t.Fatalf("the response holds a key: %s", raw)
	}
	if _, ok := e.srv.setupStages.Peek(stageID); !ok {
		t.Fatal("the listing used the import up")
	}

	if code, res, raw := modelsReq(t, e, map[string]any{"stageId": stageID, "index": 0, "model": "m-2"}); code != 200 || res["duplicateOf"] != nil {
		t.Fatalf("another name is another service: %d %s", code, raw)
	}
	// the name a copy did bring is its own match (the inspect already said so)
	m2 := e.inspect(t, map[string]any{"text": `[{"baseURL":"` + up.URL + `/v1","model":"m-1"}]`})
	if models := listOf(m2, "models"); len(models) != 1 || models[0].(map[string]any)["duplicateOf"] != saved {
		t.Fatalf("a named copy is matched by the inspect: %v", models)
	}
}
