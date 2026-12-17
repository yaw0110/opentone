package api

import (
	"testing"
)

// The listing bypassed the sidecar's outgoing rules: netguard.Client refuses this machine and the LAN
// for every request a plugin makes, and the key is carried with this one.
func TestAgentModelsUsesTheOutgoingRules(t *testing.T) {
	up, _, _ := listServer(t, 200, `{"data":[{"id":"a"}]}`)
	e := newSetupEnv(t)
	code, res, raw := modelsReq(t, e, map[string]any{"baseURL": up.URL + "/v1", "apiKey": "k"})
	if code != 200 || res["ok"] != false {
		t.Fatalf("a loopback service was asked: %d %s", code, raw)
	}
}
