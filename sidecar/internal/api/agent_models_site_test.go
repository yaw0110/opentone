package api

import (
	"testing"
)

// Listing follows the model service's own address rule (checkService), not the plugins' outgoing rules: a
// local model server on this machine (Ollama, LM Studio over http) is listed — the assistant itself talks
// to the same address with the same key.
func TestAgentModelsListsALocalService(t *testing.T) {
	up, _, _ := listServer(t, 200, `{"data":[{"id":"a"}]}`)
	e := newSetupEnv(t)
	code, res, raw := modelsReq(t, e, map[string]any{"baseURL": up.URL + "/v1", "apiKey": "k"})
	if code != 200 || res["ok"] != true {
		t.Fatalf("a local service was not listed: %d %s", code, raw)
	}
}

// http to anything but this machine is refused before any request (checkService), and a redirect is not
// followed: the key never leaves for another address.
func TestAgentModelsRefusesRemoteHTTP(t *testing.T) {
	e := newSetupEnv(t)
	code, res, raw := modelsReq(t, e, map[string]any{"baseURL": "http://192.0.2.1/v1", "apiKey": "k"})
	if code == 200 && res["ok"] == true {
		t.Fatalf("remote http was asked: %d %s", code, raw)
	}
}
