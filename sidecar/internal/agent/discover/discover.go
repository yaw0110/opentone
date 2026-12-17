// Package discover asks the two services the model form knows run on this machine (Ollama on 11434,
// LM Studio on 1234) for their models, and lists the models of any OpenAI-compatible service.
//
// Nothing here runs on its own: Detect is called when the setting page's model form opens or a new
// service is started, List when the user names a service; there is no polling and no background work
// (docs/wiki/agent/model-services.md).
package discover

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/yaw0110/opentone/sidecar/internal/agent/catalog"
	"github.com/yaw0110/opentone/sidecar/internal/agent/provider"
)

// The ports of the two local services (the catalog's local entries).
const (
	OllamaPort   = 11434
	LMStudioPort = 1234
)

// Timeout is how long one local service has to answer /v1/models. The two are asked at the same time,
// so opening the form waits at most this long.
var Timeout = 800 * time.Millisecond

// maxModels is the most model ids one listing returns (a gateway can list thousands).
const maxModels = 2000

// maxListBytes is the most of a /models body that is read.
const maxListBytes = 2 << 20

// Detector asks the local services. Empty bases use the two fixed addresses; bases set in the
// sidecar's command line (testing only, like --plugin-allow-loopback) are asked in their place, so
// the end-to-end tests can run a fake local model on another port. It changes behaviour only: no
// route, no field and no tool tells the app.
type Detector struct {
	Base           string // in place of both, unless Override is set
	OllamaOverride string // in place of Ollama only (--agent-detect-ollama; testing only)
	LMOverride     string // in place of LM Studio only (--agent-detect-lmstudio; testing only)
	HTTP           *http.Client
	Timeout        time.Duration // 0 = Timeout
}

// New is a Detector with the default wait and one base for both services.
func New(base string) *Detector { return &Detector{Base: clean(base)} }

// NewOverrides is a Detector with a base per service; an empty one keeps that service's fixed address.
func NewOverrides(ollama, lmstudio string) *Detector {
	return &Detector{OllamaOverride: clean(ollama), LMOverride: clean(lmstudio)}
}

func clean(base string) string { return strings.TrimRight(strings.TrimSpace(base), "/") }

// AnyOverride reports whether a base was set at all (the sidecar logs the testing-only switches).
func (d *Detector) AnyOverride() bool {
	return d != nil && (d.Base != "" || d.OllamaOverride != "" || d.LMOverride != "")
}

// baseFor is the address asked for one local service.
func (d *Detector) baseFor(id, fixed string) string {
	if d == nil {
		return fixed
	}
	if d.Base != "" {
		return d.Base
	}
	if id == "ollama" && d.OllamaOverride != "" {
		return d.OllamaOverride
	}
	if id == "lmstudio" && d.LMOverride != "" {
		return d.LMOverride
	}
	return fixed
}

func (d *Detector) timeout() time.Duration {
	if d != nil && d.Timeout > 0 {
		return d.Timeout
	}
	return Timeout
}

// Found is one local service that answered, with the models it lists.
type Found struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	BaseURL string   `json:"baseURL"`
	Models  []string `json:"models"`
}

// Result is what Detect found. Found is never nil (no service: an empty list).
type Result struct {
	Found []Found `json:"found"`
}

type target struct {
	ID   string
	Name string
	Base string
}

// targets are the addresses to ask: the two local services, or the test-only override in their place.
func (d *Detector) targets() []target {
	var out []target
	for _, id := range []string{"ollama", "lmstudio"} {
		p, ok := catalog.Get(id)
		if !ok || !p.Local || p.API == "" {
			continue
		}
		out = append(out, target{ID: id, Name: p.Title(), Base: d.baseFor(id, clean(p.API))})
	}
	return out
}

// Detect asks every target at the same time and returns the ones that listed at least one model.
// A service that is not running, does not answer in Timeout, or answers something that is not a model
// list is simply absent: this is a convenience, not an error path.
func (d *Detector) Detect(ctx context.Context) (*Result, error) {
	list := d.targets()
	found := make([]Found, len(list))
	ok := make([]bool, len(list))
	var wg sync.WaitGroup
	wait := d.timeout()
	for i := range list {
		wg.Add(1)
		go func() {
			defer wg.Done()
			t := list[i]
			ids, err := listAt(ctx, t.Base, "", d.client(), wait)
			if err != nil || len(ids) == 0 {
				return
			}
			found[i], ok[i] = Found{ID: t.ID, Name: t.Name, BaseURL: t.Base, Models: ids}, true
		}()
	}
	wg.Wait()
	out := make([]Found, 0, len(list))
	seen := map[string]bool{}
	for i := range found {
		if ok[i] && !seen[found[i].BaseURL] { // one override address both targets share: once
			seen[found[i].BaseURL] = true
			out = append(out, found[i])
		}
	}
	return &Result{Found: out}, nil
}

func (d *Detector) client() *http.Client {
	if d != nil && d.HTTP != nil {
		return d.HTTP
	}
	return client()
}

var (
	httpOnce   sync.Once
	httpClient *http.Client
)

// client is the shared client. No proxy: a local service and a gateway are reached directly, never
// through whatever proxy the desktop session has; a short dial; no total timeout (each call bounds
// itself, so a long model list is not cut off).
func client() *http.Client {
	httpOnce.Do(func() {
		httpClient = &http.Client{Transport: &http.Transport{
			Proxy:               nil,
			DialContext:         (&net.Dialer{Timeout: 5 * time.Second}).DialContext,
			TLSHandshakeTimeout: 5 * time.Second,
			MaxIdleConns:        4,
			IdleConnTimeout:     30 * time.Second,
		}}
	})
	return httpClient
}

// listAt asks {baseURL}/models and returns its model ids.
func listAt(ctx context.Context, baseURL, apiKey string, hc *http.Client, wait time.Duration) ([]string, error) {
	if baseURL == "" {
		return nil, &provider.Error{Code: provider.CodeNotConfig, Message: "还没有填写接口地址", Hint: "请先选择服务商或填写接口地址"}
	}
	if u, err := url.Parse(baseURL); err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, &provider.Error{Code: provider.CodeUnreachable, Message: "接口地址无效", Hint: "请填写完整地址，例如 https://api.deepseek.com"}
	}
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/models", nil)
	if err != nil {
		return nil, &provider.Error{Code: provider.CodeUnreachable, Message: "接口地址无效", Hint: "请填写完整地址，例如 https://api.deepseek.com"}
	}
	req.Header.Set("Accept", "application/json")
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}
	resp, err := hc.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, &provider.Error{Code: provider.CodeUnreachable, Message: "模型服务没有在" + fmtSeconds(wait) + "内回答",
				Hint: "请检查接口地址与网络，或在下面手填模型名", Transient: true}
		}
		return nil, &provider.Error{Code: provider.CodeUnreachable, Message: "连不上模型服务", Hint: "请检查接口地址和网络，或在下面手填模型名"}
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, maxListBytes))
	if resp.StatusCode/100 != 2 {
		return nil, provider.ErrFor(resp.StatusCode, string(raw))
	}
	ids := parse(raw)
	if len(ids) == 0 {
		return nil, &provider.Error{Code: provider.CodeBadResponse, Message: "这个服务没有给出模型列表",
			Hint: "请在下面手填模型名"}
	}
	return ids, nil
}

func fmtSeconds(d time.Duration) string {
	if d%time.Second == 0 {
		return fmt.Sprintf("%d 秒", int(d/time.Second))
	}
	return " " + d.Round(100*time.Millisecond).String() + " "
}

// parse reads OpenAI's {"data":[{"id":"…"}]} (also a bare array of ids or of objects) and returns the
// ids, sorted and de-duplicated.
func parse(raw []byte) []string {
	var doc struct {
		Data []json.RawMessage `json:"data"`
	}
	items := []json.RawMessage{}
	if err := json.Unmarshal(raw, &doc); err == nil {
		items = doc.Data
	} else {
		_ = json.Unmarshal(raw, &items)
	}
	seen := map[string]bool{}
	ids := make([]string, 0, len(items))
	for _, it := range items {
		var s string
		var o struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(it, &s) != nil && json.Unmarshal(it, &o) != nil {
			continue
		}
		id := strings.TrimSpace(firstNonEmpty(o.ID, s))
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
		if len(ids) >= maxModels {
			break
		}
	}
	sort.Strings(ids)
	return ids
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
