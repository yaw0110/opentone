package catalog

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"
)

// The snapshot loads and every provider has a usable address: https, or plain http to this machine
// for the two local services.
func TestSnapshotLoadsAndEveryProviderHasAnAddress(t *testing.T) {
	all, err := All()
	if err != nil {
		t.Fatal(err)
	}
	if len(all) < 100 {
		t.Fatalf("only %d providers", len(all))
	}
	local := 0
	for id, p := range all {
		if p.ID != id || p.Title() == "" { // the name is dropped when it only repeats the id
			t.Errorf("%s: bad entry %s", id, p.ID)
		}
		u, err := url.Parse(p.API)
		if err != nil || u.Host == "" {
			t.Errorf("%s: api %q", id, p.API)
			continue
		}
		switch {
		case u.Scheme == "https":
		case u.Scheme == "http" && (u.Hostname() == "127.0.0.1" || u.Hostname() == "localhost") && p.Local:
			local++
		default:
			t.Errorf("%s: api %q is neither https nor a local service", id, p.API)
		}
	}
	if local != 2 {
		t.Fatalf("local services: %d", local)
	}
	if url, fetched, license := Source(); !strings.Contains(url, "models.dev") || fetched == "" || !strings.Contains(license, "MIT") {
		t.Fatalf("source %q %q %q", url, fetched, license)
	}
	if Fetched == "" || !strings.HasPrefix(Fetched, "20") {
		t.Fatalf("Fetched %q", Fetched)
	}
}

// The snapshot file is embedded as is: it must stay under 1 MB (the task caps it there).
func TestSnapshotSize(t *testing.T) {
	var doc struct {
		Providers map[string]Provider `json:"providers"`
	}
	if err := json.Unmarshal(snapshot, &doc); err != nil {
		t.Fatal(err)
	}
	if len(snapshot) > 1<<20 {
		t.Fatalf("catalog.json is %d bytes", len(snapshot))
	}
	// GET /api/agent/presets sends all of it, models included: 1 MB of JSON is more than a phone
	// should hold for a form that shows nine cards.
	if len(snapshot) > 512<<10 {
		t.Errorf("catalog.json is %d bytes, more than the 512 KB the form is meant to carry", len(snapshot))
	}
}

func TestByEnv(t *testing.T) {
	p, ok := ByEnv("DEEPSEEK_API_KEY")
	if !ok || p.ID != "deepseek" || p.API != "https://api.deepseek.com" {
		t.Fatalf("deepseek: %+v %v", p, ok)
	}
	// several gateways accept OPENAI_API_KEY; the service that owns it wins
	if p, ok := ByEnv("OPENAI_API_KEY"); !ok || p.ID != "openai" || !strings.HasPrefix(p.API, "https://") {
		t.Fatalf("openai: %+v %v", p, ok)
	}
	if _, ok := ByEnv("NOPE_NOT_A_KEY"); ok {
		t.Fatal("unknown env matched")
	}
	if _, ok := ByEnv(""); ok {
		t.Fatal("empty env matched")
	}
	// case-insensitive, and services without an address in models.dev have the supplement's one
	if p, ok := ByEnv("xai_api_key"); !ok || p.API != "https://api.x.ai/v1" {
		t.Fatalf("xai: %+v %v", p, ok)
	}
}

func TestProviderForAndContextWindow(t *testing.T) {
	if p, ok := ProviderFor("https://api.deepseek.com/"); !ok || p.ID != "deepseek" {
		t.Fatalf("deepseek by url: %+v %v", p, ok)
	}
	if p, ok := ProviderFor("HTTPS://api.deepseek.com"); !ok || p.ID != "deepseek" {
		t.Fatalf("scheme and host are case-insensitive: %+v %v", p, ok)
	}
	if p, ok := ProviderFor("https://api.openai.com/v1"); !ok || p.ID != "openai" {
		t.Fatalf("openai: %+v %v", p, ok)
	}
	// a port on the same host: the provider's own models still apply
	if p, ok := ProviderFor("https://api.openai.com:443/v1"); !ok || p.ID != "openai" {
		t.Fatalf("openai with port: %+v %v", p, ok)
	}
	// a service on this machine that is not one of the two local ones is nobody's
	if p, ok := ProviderFor("http://localhost:8080/v1"); ok {
		t.Fatalf("localhost:8080 matched %s", p.ID)
	}
	// Ollama on another port is still Ollama
	if p, ok := ProviderFor("http://127.0.0.1:11434/v1/"); !ok || p.ID != "ollama" || !p.Local {
		t.Fatalf("ollama: %+v %v", p, ok)
	}
	if p, ok := ProviderFor("https://my-own-gateway.example.com/v1"); ok {
		t.Fatalf("unknown host matched %s", p.ID)
	}
	// context windows come from limit.context
	ds := "https://api.deepseek.com"
	if win := ContextWindow(ds, "deepseek-v4-pro"); win != 1048576 {
		t.Fatalf("deepseek-v4-pro: %d (models.dev says 1048576)", win)
	}
	if ContextWindow(ds, "no-such-model-xyz") != 0 {
		t.Fatal("unknown model answered")
	}
	if ContextWindow("https://nobody.example.com/v1", "m") != 0 {
		t.Fatal("unknown service answered")
	}
}

func TestModelFields(t *testing.T) {
	p, ok := Get("deepseek")
	if !ok || len(p.Models) == 0 {
		t.Fatalf("deepseek %v", ok)
	}
	withTools, withLimit := 0, 0
	for _, m := range p.Models {
		if m.ToolCall != nil && *m.ToolCall {
			withTools++
		}
		if m.Limit != nil && m.Limit.Context > 0 {
			withLimit++
		}
	}
	if withTools == 0 || withLimit == 0 {
		t.Fatalf("tool_call %d, limit %d", withTools, withLimit)
	}
	// the pinned services the model form shows first all exist
	for _, id := range TopPinned {
		if _, ok := Get(id); !ok {
			t.Errorf("pinned %s missing from the snapshot", id)
		}
	}
}

func TestUnknownProvider(t *testing.T) {
	if _, ok := Get("no-such-provider"); ok {
		t.Fatal("unknown provider found")
	}
}

// Two programs on this machine differ by port and nothing else: only the port the catalog names is
// that service, whichever way the loopback address is spelled.
func TestProviderForLocalHostAndPort(t *testing.T) {
	if p, ok := ProviderFor("http://127.0.0.1:11434"); !ok || p.ID != "ollama" {
		t.Fatalf("ollama without /v1: %+v %v", p, ok)
	}
	if p, ok := ProviderFor("http://localhost:11434/v1"); !ok || p.ID != "ollama" {
		t.Fatalf("ollama as localhost: %+v %v", p, ok)
	}
	if p, ok := ProviderFor("http://127.0.0.1:1234/v1/"); !ok || p.ID != "lmstudio" {
		t.Fatalf("lmstudio: %+v %v", p, ok)
	}
	for _, u := range []string{
		"http://127.0.0.1:7860/v1",  // a local UI on the same machine
		"http://127.0.0.1:8080/v1",  //
		"http://localhost:3000/v1",  //
		"http://127.0.0.1/v1",       // no port at all is no service either
		"http://127.0.0.2:11434/v1", // another loopback address, not Ollama's
		"http://127.0.0.1:11435/v1", // one port off
		// the two other spellings of this machine, on a port that is not Ollama's or LM Studio's
		"http://localhost:11435/v1",
		"http://localhost:11436/v1",
		"http://localhost:8571/v1", // LM Studio on its other port is still some other program
		"http://localhost:8080/v1",
		"http://[::1]:11434/v1", // the same port on another loopback name is not matched by name alone
		"http://[::1]:8080/v1",
	} {
		if p, ok := ProviderFor(u); ok {
			t.Errorf("%s matched %s", u, p.ID)
		}
	}
	// a remote host is still matched without its port, and below its api path (a proxy or a longer
	// path on the same vendor's host still takes that vendor's key)
	if p, ok := ProviderFor("https://api.deepseek.com:443/v1"); !ok || p.ID != "deepseek" {
		t.Fatalf("deepseek with port: %+v %v", p, ok)
	}
	if p, ok := ProviderFor("https://api.openai.com/v1/x"); !ok || p.ID != "openai" {
		t.Fatalf("below the api path: %+v %v", p, ok)
	}
	// an api that lives on a path only matches under that path (api.deepseek.com's api is the bare
	// host, so any path under it is still deepseek; api.openai.com/v1's is not)
	if p, ok := ProviderFor("https://api.openai.com/other"); ok && p.ID == "openai" {
		t.Fatalf("a path outside the api path matched openai")
	}
}

// The name to show is a name, not a spelling of the address: the snapshot drops a name that only
// repeats its id, and the id is read back in title case (an own spelling such as OpenAI is stored).
func TestProviderTitle(t *testing.T) {
	for id, want := range map[string]string{
		"openai":   "OpenAI",
		"deepseek": "DeepSeek",
		"xai":      "xAI",
		"alibaba":  "通义千问（阿里云百炼）",
		"ollama":   "Ollama（本机）",
		"lmstudio": "LM Studio（本机）",
	} {
		p, ok := Get(id)
		if !ok || p.Title() != want {
			t.Errorf("%s: %q", id, p.Title())
		}
	}
	// no service is ever shown with an empty name
	all, err := All()
	if err != nil {
		t.Fatal(err)
	}
	for id, p := range all {
		if p.Title() == "" {
			t.Errorf("%s: no name", id)
		}
	}
	// an id the snapshot keeps no name for is read back in title case, not as the address spells it
	if got := (Provider{ID: "some-gateway"}).Title(); got != "Some Gateway" {
		t.Errorf("title case: %q", got)
	}
}

// The domestic addresses are the domestic ones (an international address would reject a key made on
// the domestic site), and Perplexity (no /models endpoint) is not offered.
func TestDomesticAddresses(t *testing.T) {
	for id, want := range map[string]string{
		"deepseek":    "https://api.deepseek.com",
		"alibaba":     "https://dashscope.aliyuncs.com/compatible-mode/v1",
		"moonshotai":  "https://api.moonshot.cn/v1",
		"zhipuai":     "https://open.bigmodel.cn/api/paas/v4",
		"siliconflow": "https://api.siliconflow.cn/v1",
	} {
		p, ok := Get(id)
		if !ok || p.API != want {
			t.Errorf("%s: %q", id, p.API)
		}
	}
	if p, ok := Get("perplexity"); ok {
		t.Errorf("perplexity is offered: %s", p.API)
	}
}

// Presets is the model form's pinned cards: the services named by TopPinned, in that order, each a
// template (address, env names, document link) with its models in id order - never a key, which the
// snapshot does not contain at all. Every pinned service is in the snapshot: a card that disappears
// because the snapshot changed its id is a bug, not a shorter list.
func TestPresetsPinnedOrderAndModels(t *testing.T) {
	for _, id := range TopPinned {
		if _, ok := Get(id); !ok {
			t.Errorf("pinned %q is not in the snapshot", id)
		}
	}
	got := Presets()
	if len(got) == 0 || len(got) != len(TopPinned) {
		t.Fatalf("%d presets, want %d pinned", len(got), len(TopPinned))
	}
	for i, p := range got {
		if p.ID != TopPinned[i] {
			t.Errorf("%d: %s, want %s", i, p.ID, TopPinned[i])
		}
		if p.Title() == "" {
			t.Errorf("%s: no name", p.ID)
		}
		if !strings.HasPrefix(p.API, "http") {
			t.Errorf("%s: no address %q", p.ID, p.API)
		}
		if p.Doc == "" {
			t.Errorf("%s: no document link (the form links 「去申请 Key」 to it)", p.ID)
		}
		if p.Local && len(p.Env) != 0 {
			t.Errorf("%s: a local service takes no key, env %v", p.ID, p.Env)
		}
		if !p.Local && len(p.Env) == 0 {
			t.Errorf("%s: no environment variable name", p.ID)
		}
		// Ollama's models are whatever the user pulled: the catalog lists none for it (the form asks the
		// local service, GET /api/agent/detect).
		if len(p.Models) == 0 && p.ID != "ollama" {
			t.Errorf("%s: no models", p.ID)
		}
		for j, m := range p.Models {
			if j > 0 && p.Models[j-1].ID >= m.ID {
				t.Errorf("%s: models not in id order at %d (%q then %q)", p.ID, j, p.Models[j-1].ID, m.ID)
				break
			}
			if m.ID == "" || m.ID != m.Model.ID {
				t.Errorf("%s: model id %q / %q", p.ID, m.ID, m.Model.ID)
			}
		}
		if p.Models != nil && len(p.Models) > 0 {
			// the snapshot's own map still answers Get: a preset only adds the order
			if g, ok := Get(p.ID); !ok || g.Models[p.Models[0].ID].ID == "" {
				t.Errorf("%s: Get does not describe the same provider", p.ID)
			}
		}
	}
	// a pinned id the snapshot lacks is left out, not padded with an empty entry
	for _, id := range []string{"deepseek", "alibaba", "moonshotai", "zhipuai", "siliconflow", "openrouter", "openai", "ollama", "lmstudio"} {
		found := false
		for _, p := range got {
			found = found || p.ID == id
		}
		if !found {
			t.Errorf("%s missing from the presets", id)
		}
	}
}

// Tools is the catalog's tool_call: only an explicit false says the assistant cannot use the model.
func TestModelTools(t *testing.T) {
	no, yes := false, true
	if (Model{ID: "x", ToolCall: &no}).Tools() {
		t.Error("tool_call false: Tools")
	}
	if !(Model{ID: "x", ToolCall: &yes}).Tools() || !(Model{ID: "x"}).Tools() {
		t.Error("unknown or true must be offered")
	}
}
