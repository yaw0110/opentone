package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The confirmation's 「测试」: a staged service is tested with the key the import brought, the key
// stays in the sidecar, and the import is not used up by the test.
func TestSetupStagedServiceTestUsesItsOwnKey(t *testing.T) {
	var gotAuth string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"ok\"}}]}\n\ndata: [DONE]\n\n"))
	}))
	t.Cleanup(up.Close)

	e := newSetupEnv(t)
	m := e.inspect(t, map[string]any{"text": `[{"baseURL":"` + up.URL + `/v1","apiKey":"sk-staged-test-key","model":"m-1"}]`})
	stageID := m["stageId"].(string)

	code, body, raw := e.do(t, "POST", "/api/agent/config/test", map[string]any{"stageId": stageID, "index": 0})
	if code != 200 {
		t.Fatalf("%d %s", code, raw)
	}
	if body["ok"] != true {
		t.Fatalf("the service answered but the test says: %s", raw)
	}
	if gotAuth != "Bearer sk-staged-test-key" {
		t.Fatalf("the test did not use the import's key: %q", gotAuth)
	}
	if strings.Contains(raw, "sk-staged-test-key") {
		t.Fatalf("the response holds the key: %s", raw)
	}
	// the import is still there to confirm
	if _, ok := e.srv.setupStages.Peek(stageID); !ok {
		t.Fatal("testing a service used the import up")
	}
	if code, res, raw := e.do(t, "POST", "/api/setup/apply", map[string]any{"stageId": stageID,
		"models": []map[string]any{{"index": 0}}}); code != 200 || len(listOf(res, "models")) != 1 {
		t.Fatalf("apply after the test: %d %s", code, raw)
	}
}

// An import that is gone, or a service index it does not have, is refused with the import's own reason.
func TestSetupStagedServiceTestRefusesBadStage(t *testing.T) {
	e := newSetupEnv(t)
	m := e.inspect(t, map[string]any{"text": "DEEPSEEK_API_KEY=sk-x\n"})
	code, _, raw := e.do(t, "POST", "/api/agent/config/test", map[string]any{"stageId": m["stageId"], "index": 7})
	if code != 400 || !strings.Contains(raw, "过期") {
		t.Fatalf("%d %s", code, raw)
	}
	if code, _, raw := e.do(t, "POST", "/api/agent/config/test", map[string]any{"stageId": "nope", "index": 0}); code != 400 || !strings.Contains(raw, "过期") {
		t.Fatalf("%d %s", code, raw)
	}
}
