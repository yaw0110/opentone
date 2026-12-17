package setup

import (
	"fmt"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/yaw0110/opentone/sidecar/internal/agent/catalog"
)

// The model shapes (R1, the models table). Each one is a separate reader so a new shape (LibreChat,
// Continue, Open WebUI …) is one function and one case in readModelText, and only that shape's test
// changes. A Service carries no credential: the key stays in the sidecar's staging area (Service.APIKey,
// never serialised), and nothing here logs a value.

// readModelText adds the services found in one text and reports whether it recognised the shape. A
// non-nil error is a readable reason the shape was recognised but nothing in it can be used.
func (r *Result) readModelText(text, name string, modelsBefore int) (bool, error) {
	text = strings.TrimPrefix(text, "\uFEFF")
	switch {
	case isAgentToml(text):
		return r.readAgentToml(text, name)
	case looksJSON(text):
		return r.readLooseJSON(text, name, modelsBefore)
	case looksYAMLList(text):
		return r.readLiteLLM(text, name)
	case looksEnv(text):
		return r.readEnv(text, name)
	}
	return false, nil
}

func (r *Result) addModel(m *Model) { r.Models = append(r.Models, *m) }

// ---- environment variables ----

var (
	// a variable name
	envNameRe = regexp.MustCompile(`^[A-Z][A-Z0-9_]*$`)
	// a value as a file writes it: one token (a sentence that happens to contain NAME=… is prose)
	envValueRe = regexp.MustCompile(`^[^\s，。]+$`)
)

// looksEnv is true when every line that is not blank and not a comment is a NAME=value line with a
// single-token value — or, for a README-style file with only commented-out lines, when one of them
// names a key of a service the catalog knows ("# OPENAI_API_KEY=…").
func looksEnv(text string) bool {
	lines := 0
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		k, v, ok := strings.Cut(strings.TrimPrefix(line, "export "), "=")
		if !ok || !envNameRe.MatchString(k) || !envValueRe.MatchString(strings.Trim(strings.TrimSpace(v), `"'`)) {
			continue // a line that is not an assignment (prose) is ignored, as a .env reader would
		}
		lines++
	}
	if lines == 0 {
		// a README-style file: only commented-out assignments, show the shape when a known key is there
		for _, k := range commentVars(text) {
			if p, ok := catalog.ByEnv(k); ok && p.API != "" {
				return true
			}
		}
		return false
	}
	return true
}

// commentVars are the NAME=value lines that sit behind a comment marker in the same text.
func commentVars(text string) []string {
	var out []string
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "#") && !strings.HasPrefix(line, ";") {
			continue
		}
		line = strings.TrimSpace(strings.TrimLeft(line, "#;"))
		line = strings.TrimPrefix(line, "export ")
		if k, _, ok := strings.Cut(line, "="); ok && k == strings.TrimSpace(k) && !strings.ContainsAny(k, " \t:\"'") && k != "" {
			out = append(out, k)
		}
	}
	return out
}

// envVars reads NAME=value lines: an optional "export", quotes, a trailing # comment, and lines that
// are not assignments at all (prose) are skipped. Values that only point at something else
// (os.environ/…, ${…}, "os.environ") count as not given.
func envVars(text string) [][2]string {
	var out [][2]string
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		if k != strings.TrimSpace(k) || strings.ContainsAny(k, " \t:\"'") {
			continue
		}
		if i := strings.Index(v, " #"); i >= 0 && !strings.HasPrefix(v, "\"") && !strings.HasPrefix(v, "'") {
			v = strings.TrimSpace(v[:i])
		}
		v = strings.Trim(v, `"'`)
		if k == "" || v == "" || v == "os.environ" || strings.HasPrefix(v, "os.environ/") || strings.HasPrefix(v, "${") {
			continue
		}
		out = append(out, [2]string{k, v})
	}
	return out
}

// readEnv reads an environment file into one service. The service is named by its keys: OPENAI_API_KEY /
// OPENAI_BASE_URL, or any of the names in the catalog (DEEPSEEK_API_KEY …), whose address the catalog
// then supplies. A key from a provider the catalog does not know and no address is refused with a
// readable reason.
func (r *Result) readEnv(text, name string) (bool, error) {
	vars := envVars(text)
	if len(vars) == 0 {
		return true, badf("%s 里没有能读的变量：Key 与地址都要写成 NAME=value（注释掉的不算，去掉行首的 # 即可）", nameOr(name))
	}
	var base, key, model, keyName, baseName string
	// an address with the same name as the key belongs to it (DEEPSEEK_BASE_URL + DEEPSEEK_API_KEY);
	// OPENAI_BASE_URL is the address of the openai service itself
	named := map[string]string{}
	for _, kv := range vars {
		k, v := kv[0], kv[1]
		switch {
		case strings.HasSuffix(k, "_BASE_URL"):
			named[strings.TrimSuffix(k, "_BASE_URL")] = v
			if base == "" || k == "OPENAI_BASE_URL" {
				base, baseName = v, k
			}
		case strings.HasSuffix(k, "_API_BASE") || strings.HasSuffix(k, "_API_URL") || k == "BASE_URL":
			if base == "" || k == "OPENAI_BASE_URL" {
				base, baseName = v, k
			}
		case strings.HasSuffix(k, "_API_KEY") || strings.HasSuffix(k, "_AUTH_TOKEN") || k == "API_KEY":
			if key == "" || k == "OPENAI_API_KEY" {
				key, keyName = v, k
			}
		case strings.HasSuffix(k, "_BASEURL"):
			named[strings.TrimSuffix(k, "_BASEURL")] = v
		case k == "OPENAI_MODEL" || k == "MODEL" || k == "MODEL_NAME":
			if model == "" {
				model = v
			}
		case strings.HasSuffix(k, "_MODEL") || k == "MODEL_ID":
			// the model of the service whose key or address shares its prefix (DEEPSEEK_MODEL,
			// EXAMPLE_MODEL): not a convention of any SDK, recognised and used only alongside that
			// service — a stray XXX_MODEL alone is still no service
			named[strings.TrimSuffix(k, "_MODEL")] = "model:" + v
		}
	}
	// a model named for the same service the key (or failing that the address) is named for
	if model == "" && keyName != "" {
		if v, ok := named[keyPrefix(keyName)]; ok && strings.HasPrefix(v, "model:") {
			model = strings.TrimPrefix(v, "model:")
		}
	}
	if model == "" && baseName != "" {
		if v, ok := named[strings.TrimSuffix(baseName, "_BASE_URL")]; ok && strings.HasPrefix(v, "model:") {
			model = strings.TrimPrefix(v, "model:")
		}
	}
	// the address that goes with the key: the XX_BASE_URL of its own name first, then the catalog's
	// address for it. Only a key with neither keeps the generic address (OPENAI_BASE_URL).
	if own, ok := named[keyPrefix(keyName)]; ok && keyName != "" {
		base = own
	} else if keyName != "" {
		if p, ok := catalog.ByEnv(keyName); ok {
			base = p.API
		}
	}
	fromComment := false
	if base == "" {
		// a README-style file: the name only shows up behind a comment marker
		for _, k := range commentVars(text) {
			if p, ok := catalog.ByEnv(k); ok {
				base, keyName, fromComment = p.API, k, true
				break
			}
		}
	}
	switch {
	case base == "" && keyName != "":
		return true, badf("%s 里只有 %s，不知道它属于哪个服务商，缺接口地址（再加一行 XXX_BASE_URL=https://… 即可）", nameOr(name), keyName)
	case base == "":
		if baseName != "" {
			return true, badf("%s 里没有 Key：只有地址没有 Key 不算一个模型服务", nameOr(name))
		}
		return true, badf("%s 里没有接口地址与 Key。%s", nameOr(name), modelFormats)
	case key == "" && !fromComment && !isLoopbackURL(base):
		// an address off this machine without a key: nothing to sign in with, so it is not imported
		// (the rest of the file still is). This machine's own models (Ollama, LM Studio) need none.
		r.skip(nameOr(name), fmt.Sprintf("缺 Key：%s 是远程服务，要先有 Key 才能用（在这个文件里写上 %s=…）",
			oneLine(base, 60), firstNonEmpty(keyName, "OPENAI_API_KEY")))
		return true, nil
	}
	m, err := newModel(envDisplayName(keyName, base), base, key, model, 0, srcOf(name, keyName))
	if err != nil {
		return true, err
	}
	r.addModel(m)
	return true, nil
}

// keyPrefix is the service part of a variable's name: DEEPSEEK_API_KEY -> DEEPSEEK.
func keyPrefix(name string) string {
	for _, suf := range []string{"_API_KEY", "_AUTH_TOKEN", "_KEY", "_TOKEN"} {
		if strings.HasSuffix(name, suf) && len(name) > len(suf) {
			return strings.TrimSuffix(name, suf)
		}
	}
	return ""
}

// isLoopbackURL is an address on this machine (any port).
func isLoopbackURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return false
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	switch strings.ToLower(u.Hostname()) {
	case "127.0.0.1", "localhost", "::1":
		return len(u.Port()) > 0 || u.Hostname() == "localhost"
	}
	return false
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func srcOf(name, varName string) string {
	if varName != "" {
		return varName
	}
	return nameOr(name)
}

func envDisplayName(keyName, base string) string {
	if p, ok := catalog.ProviderFor(base); ok {
		return p.Name
	}
	if keyName != "" {
		return strings.TrimSuffix(strings.TrimSuffix(keyName, "_API_KEY"), "_KEY")
	}
	return hostOfURL(base)
}

// ---- LiteLLM model_list ----

func looksYAMLList(text string) bool {
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "model_list:") {
			return true
		}
	}
	return false
}

type litellmConfig struct {
	ModelList []struct {
		ModelName AnyString `yaml:"model_name"`
		Params    struct {
			Model   AnyString `yaml:"model"`
			APIBase AnyString `yaml:"api_base"`
			APIKey  AnyString `yaml:"api_key"`
		} `yaml:"litellm_params"`
	} `yaml:"model_list"`
}

// AnyString reads a YAML scalar whatever it looks like (a number, a bool, a string).
type AnyString string

func (s *AnyString) UnmarshalYAML(node *yaml.Node) error {
	*s = AnyString(strings.TrimSpace(node.Value))
	return nil
}

// readLiteLLM reads each model_list entry as one service. A "openai/…"-style routing prefix is dropped
// from the model name; api_key: os.environ/XXX means the file does not carry the key; an entry with no
// api_base gets its address from the catalog by prefix, else it is refused with a readable reason.
func (r *Result) readLiteLLM(text, name string) (bool, error) {
	var cfg litellmConfig
	if err := yaml.Unmarshal([]byte(text), &cfg); err != nil {
		// the whole file is one YAML document; report the reason without the raw node dump
		return true, badf("%s 不是合格的 YAML（检查缩进与冒号）", nameOr(name))
	}
	if len(cfg.ModelList) == 0 {
		return true, badf("%s 里的 model_list 是空的", nameOr(name))
	}
	for i, item := range cfg.ModelList {
		where := whereOf(name, i)
		raw := strings.TrimSpace(string(item.Params.Model))
		if raw == "" {
			r.skip(where, "缺少 litellm_params.model（要写成 服务商/模型名，例如 deepseek/deepseek-chat）")
			continue
		}
		prefix, modelName := "", raw
		if p, rest, ok := strings.Cut(raw, "/"); ok {
			prefix, modelName = strings.ToLower(p), rest
		}
		base := strings.TrimSpace(string(item.Params.APIBase))
		if base == "" {
			if prefix == "" {
				r.skip(where, "模型 "+raw+" 没有写服务商前缀，也没有 api_base，缺接口地址")
				continue
			}
			p, ok := catalog.Get(providerIDForPrefix(prefix))
			if !ok || p.API == "" {
				r.skip(where, "模型 "+raw+" 的服务商 "+prefix+" 不在内置目录里，缺 api_base")
				continue
			}
			base = p.API
		}
		key := strings.TrimSpace(string(item.Params.APIKey))
		if strings.HasPrefix(key, "os.environ/") || strings.HasPrefix(key, "${") {
			key = "" // the file does not carry the key
		}
		display := strings.TrimSpace(string(item.ModelName))
		if display == "" {
			display = modelName
		}
		m, err := newModel(display, base, key, modelName, 0, where)
		if err != nil {
			r.skip(where, err.Error())
			continue
		}
		r.addModel(m)
	}
	if len(r.Models) == 0 {
		return true, badf("%s 的 model_list 里没有能用的模型服务", nameOr(name))
	}
	return true, nil
}

// providerIDForPrefix maps the LiteLLM model prefixes to catalog ids (usually the id itself).
func providerIDForPrefix(prefix string) string {
	if id, ok := litellmAlias[prefix]; ok {
		return id
	}
	return prefix
}

var litellmAlias = map[string]string{"qwen": "alibaba", "dashscope": "alibaba", "moonshot": "moonshotai",
	"kimi": "moonshotai", "zhipu": "zhipuai", "glm": "zhipuai", "novita": "novita-ai", "fireworks": "fireworks-ai",
	"together": "togetherai", "together_ai": "togetherai", "lmstudio": "lmstudio"}

// ---- this app's agent.toml ----

func isAgentToml(text string) bool {
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "[[services]]") {
			return true
		}
	}
	return false
}

// readAgentToml reads this app's own agent.toml: each [[services]] is one service (moving the settings
// of another machine). The top-level fields of an old single-service file are one service too.
func (r *Result) readAgentToml(text, name string) (bool, error) {
	var file struct {
		Services []struct {
			ID            string `toml:"id"`
			BaseURL       string `toml:"baseURL"`
			APIKey        string `toml:"apiKey"`
			Model         string `toml:"model"`
			ContextWindow int    `toml:"contextWindow"`
		} `toml:"services"`
		BaseURL       string `toml:"baseURL"`
		APIKey        string `toml:"apiKey"`
		Model         string `toml:"model"`
		ContextWindow int    `toml:"contextWindow"`
	}
	if err := tomlUnmarshal([]byte(text), &file); err != nil {
		return true, badf("%s 不是合格的 TOML", nameOr(name))
	}
	type one struct {
		base, key, model string
		window           int
	}
	list := make([]one, 0, len(file.Services)+1)
	for _, s := range file.Services {
		list = append(list, one{s.BaseURL, s.APIKey, s.Model, s.ContextWindow})
	}
	if file.BaseURL != "" || file.Model != "" {
		list = append(list, one{file.BaseURL, file.APIKey, file.Model, file.ContextWindow})
	}
	if len(list) == 0 {
		return true, badf("%s 里没有 [[services]]", nameOr(name))
	}
	for i, s := range list {
		where := whereOf(name, i)
		if len(list) == 1 {
			where = nameOr(name)
		}
		if strings.TrimSpace(s.base) == "" {
			r.skip(where, "缺少 baseURL")
			continue
		}
		m, err := newModel("", s.base, s.key, s.model, s.window, where)
		if err != nil {
			r.skip(where, err.Error())
			continue
		}
		r.addModel(m)
	}
	if len(r.Models) == 0 {
		return true, badf("%s 里的服务都不能用", nameOr(name))
	}
	return true, nil
}

// ---- loose JSON (not documented as a format: recognised for tolerance) ----

// readLooseJSON reads {"base_url":…,"api_key":…,"model":…}, an array of those, or
// {"providers":{name:{baseUrl, apiKey, models:[…]}}}. Field names are matched in any case, with or
// without underscores (baseURL / baseUrl / base_url / api_base / apiBase …).
func (r *Result) readLooseJSON(text, name string, modelsBefore int) (bool, error) {
	var v any
	if err := jsonUnmarshal([]byte(text), &v); err != nil {
		return false, nil
	}
	var found []looseModel
	switch x := v.(type) {
	case []any:
		for _, item := range x {
			if obj, ok := item.(map[string]any); ok {
				found = append(found, looseFrom(obj, "")...)
			}
		}
	case map[string]any:
		if providers, ok := lookup(x, "providers").(map[string]any); ok {
			names := make([]string, 0, len(providers))
			for k := range providers {
				names = append(names, k)
			}
			sort.Strings(names)
			for _, k := range names {
				if obj, ok := providers[k].(map[string]any); ok {
					found = append(found, looseFrom(obj, k)...)
				}
			}
		} else {
			found = looseFrom(x, "")
		}
	}
	if len(found) == 0 {
		return false, nil
	}
	for _, f := range found {
		m, err := newModel(f.Name, f.BaseURL, f.APIKey, f.Model, f.ContextWindow, nameOr(name))
		if err != nil {
			r.skip(nameOr(name), err.Error())
			continue
		}
		r.addModel(m)
	}
	if len(r.Models) == modelsBefore {
		// nothing in it can be used. When the entries themselves said why (each one was skipped with
		// its own reason, under this file's name), that reason is the report; this is only the fallback.
		for _, sk := range r.Skipped {
			if sk.Name == nameOr(name) {
				return true, nil
			}
		}
		return true, badf("%s 里有接口地址但都不能用", nameOr(name))
	}
	return true, nil
}

type looseModel struct {
	BaseURL       string
	APIKey        string
	Model         string
	Name          string
	ContextWindow int
}

func looseFrom(obj map[string]any, providerName string) []looseModel {
	base := strOf(lookup(obj, "baseurl", "base_url", "apibase", "api_base", "api", "url", "endpoint"))
	if base == "" {
		return nil
	}
	one := looseModel{BaseURL: base, APIKey: strOf(lookup(obj, "apikey", "api_key", "key")), Name: providerName,
		ContextWindow: intOf(lookup(obj, "contextwindow", "context_window"))}
	if one.APIKey == "" {
		if subs := lookup(obj, "auth"); subs != nil {
			if sub, ok := subs.(map[string]any); ok {
				one.APIKey = strOf(lookup(sub, "apikey", "api_key"))
			}
		}
	}
	if m := strOf(lookup(obj, "model", "modelname", "model_name", "defaultmodel")); m != "" {
		return []looseModel{withModel(one, m)}
	}
	var models []looseModel
	if ms, ok := lookup(obj, "models").([]any); ok {
		for _, item := range ms {
			switch x := item.(type) {
			case string:
				models = append(models, withModel(one, x))
			case map[string]any:
				m := withModel(one, strOf(lookup(x, "id", "model", "name")))
				if w := intOf(lookup(x, "contextwindow", "context_window")); w > 0 {
					m.ContextWindow = w
				}
				models = append(models, m)
			}
		}
	}
	if len(models) == 0 {
		return []looseModel{one} // only an address and a key: a service with the model still to pick
	}
	return models
}

func withModel(m looseModel, model string) looseModel {
	if model != "" {
		m.Model = model
	}
	return m
}

// lookup finds a key in obj ignoring case, underscores and dashes; a missing key (or one whose value
// is an empty string) is nil.
func lookup(obj map[string]any, keys ...string) any {
	for k, v := range obj {
		n := normalizeKey(k)
		for _, want := range keys {
			if n == normalizeKey(want) {
				if s, ok := v.(string); ok && s == "" {
					return nil
				}
				return v
			}
		}
	}
	return nil
}

func normalizeKey(k string) string {
	return strings.ToLower(strings.NewReplacer("_", "", "-", "", " ", "").Replace(k))
}

// strOf is the first value that is a usable string (not a reference to something else).
func strOf(values ...any) string {
	for _, v := range values {
		s, ok := v.(string)
		if !ok {
			continue
		}
		s = strings.TrimSpace(s)
		if s == "" || strings.HasPrefix(s, "${") || strings.HasPrefix(s, "os.environ") || strings.HasPrefix(s, "{{") {
			continue
		}
		return s
	}
	return ""
}

func intOf(v any) int {
	switch x := v.(type) {
	case float64:
		if x > 0 {
			return int(x)
		}
	case string:
		var n int
		for _, c := range strings.TrimSpace(x) {
			if c < '0' || c > '9' {
				return 0
			}
			n = n*10 + int(c-'0')
		}
		return n
	}
	return 0
}

// str reads a string field of a manifest item.
func str(obj map[string]any, keys ...string) string { return strOf(lookup(obj, keys...)) }

// ---- one service ----

// newModel validates one service and fills in what the catalog knows: the display name and the context
// window (from the provider matched by the address). A local service needs no key; an http address is
// only allowed for this machine, so a key never travels in clear text (agent.SecureBaseURL's rule).
func newModel(name, base, key, model string, window int, source string) (*Model, error) {
	base, key, model = strings.TrimSpace(base), strings.TrimSpace(key), strings.TrimSpace(model)
	if base == "" {
		return nil, badf("%s 里有一项没有接口地址", source)
	}
	u, err := url.Parse(base)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil {
		return nil, badf("接口地址 %q 不是 http(s) 地址", oneLine(base, 80))
	}
	if u.Scheme == "http" {
		switch strings.ToLower(u.Hostname()) {
		case "127.0.0.1", "localhost", "::1":
		default:
			return nil, badf("接口地址 %q 是 http，只允许本机模型用 http（别的地址要用 https，Key 才不会明文发出去）", oneLine(base, 80))
		}
	}
	base = strings.TrimSuffix(base, "/")
	p, known := catalog.ProviderFor(base)
	if name == "" && known {
		name = p.Name
	}
	if name == "" {
		name = hostOfURL(base)
	}
	if window == 0 && known && model != "" {
		window = p.ContextWindow(model)
	}
	return &Model{Name: oneLine(name, 60), BaseURL: oneLine(base, 200), Host: hostOfURL(base), Model: oneLine(model, 100),
		Key: key, ContextWindow: window, Source: oneLine(source, 120)}, nil
}

func hostOfURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	return u.Host
}

func whereOf(name string, i int) string {
	return nameOr(name) + " 第 " + itoa(i+1) + " 项"
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}

func nameOr(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return "这段内容"
	}
	return path.Base(strings.ReplaceAll(name, "\\", "/"))
}

// ---- integrity (W3C SRI) ----

// integrityAlg returns sha256, sha384 or sha512 (the strongest present) when every token of the
// integrity value has one of those forms, else "".
func integrityAlg(integrity string) string {
	best := 0
	for _, tok := range strings.Fields(integrity) {
		alg, _, ok := strings.Cut(tok, "-")
		alg = strings.ToLower(alg)
		switch {
		case ok && alg == "sha256":
			best = max(best, 256)
		case ok && alg == "sha384":
			best = max(best, 384)
		case ok && alg == "sha512":
			best = max(best, 512)
		default:
			return ""
		}
	}
	switch best {
	case 256:
		return "sha256"
	case 384:
		return "sha384"
	case 512:
		return "sha512"
	}
	return ""
}

// IntegrityOK checks downloaded plugin text against an integrity value: "" (no claim) is fine; the
// strongest digest of a space-separated list must match (W3C SRI).
func IntegrityOK(integrity, body string) bool {
	integrity = strings.TrimSpace(integrity)
	if integrity == "" {
		return true
	}
	alg := integrityAlg(integrity)
	if alg == "" {
		return false
	}
	want := map[string]bool{}
	for _, tok := range strings.Fields(integrity) {
		a, b64, _ := strings.Cut(tok, "-")
		if strings.ToLower(a) == alg {
			want[b64] = true
		}
	}
	var got string
	switch alg {
	case "sha256":
		got = b64sha256(body)
	case "sha384":
		got = b64sha384(body)
	case "sha512":
		got = b64sha512(body)
	}
	return want[got]
}
