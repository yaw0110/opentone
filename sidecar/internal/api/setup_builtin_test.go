package api

import (
	"strings"
	"testing"
)

// The bundled plugin goes through the same inspect → confirm → apply as a file: origin builtin,
// recognized from its own header, and installed only when applied.
func TestSetupInspectBuiltinJamendo(t *testing.T) {
	e := newSetupEnv(t)
	m := e.inspect(t, map[string]any{"builtin": "jamendo-cc"})
	plugins := listOf(m, "plugins")
	if len(plugins) != 1 {
		t.Fatalf("plugins %v", plugins)
	}
	p := plugins[0].(map[string]any)
	if p["id"] != "jamendo-cc" || p["origin"] != "builtin" || p["name"] != "Jamendo（CC 音乐）" || p["version"] != "1.1.0" {
		t.Fatalf("preview %v", p)
	}
	settings, _ := p["settings"].([]any)
	if len(settings) != 1 {
		t.Fatalf("settings %v", settings)
	}
	if got := settings[0].(map[string]any)["default"]; got != "38d7ab83" {
		t.Fatalf("the default client_id is in the declaration: %v", got)
	}

	code, res, raw := e.do(t, "POST", "/api/setup/apply", map[string]any{"stageId": m["stageId"], "plugins": stageIDs(m)})
	if code != 200 {
		t.Fatalf("%d %s", code, raw)
	}
	if rp := listOf(res, "plugins"); len(rp) != 1 || rp[0].(map[string]any)["ok"] != true {
		t.Fatalf("apply %v", rp)
	}
	got := e.srv.plugins.List()
	if len(got) != 1 || got[0].ID != "jamendo-cc" || got[0].Origin != "builtin" || !got[0].Enabled {
		t.Fatalf("installed %+v", got)
	}
}

func TestSetupInspectUnknownBuiltin(t *testing.T) {
	e := newSetupEnv(t)
	code, m, raw := e.do(t, "POST", "/api/setup/inspect", map[string]any{"builtin": "nope"})
	if code != 400 || !strings.Contains(raw, "没有这个随 OpenTone 附带的音源") {
		t.Fatalf("%d %s", code, raw)
	}
	if len(listOf(m, "plugins")) != 0 {
		t.Fatalf("staged something: %v", m)
	}
}

// The import interfaces only take the main token: the external agent's credential is refused.
func TestSetupInspectBuiltinRefusesAgentCredential(t *testing.T) {
	e := newSetupEnv(t)
	code, _, raw := e.doAs(t, e.srv.AgentToken(), "POST", "/api/setup/inspect", map[string]any{"builtin": "jamendo-cc"})
	if code != 401 {
		t.Fatalf("%d %s", code, raw)
	}
}
