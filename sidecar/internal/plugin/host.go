package plugin

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/dop251/goja"

	"github.com/yaw0110/opentone/sidecar/internal/netguard"
)

const (
	maxResponseBytes = 5 << 20
	maxHTTPTimeout   = 15 * time.Second
	maxRedirects     = 5
	maxSleep         = 3 * time.Second
	maxStoreValue    = 64 << 10
	maxStoreTotal    = 1 << 20
	maxStoreKey      = 128
)

var allowedPorts = map[string]bool{"": true, "80": true, "443": true, "8080": true, "8443": true}

// installHost defines ot, console and nothing else.
func (v *vm) installHost() error {
	rt := v.rt
	ot := rt.NewObject()

	httpObj := rt.NewObject()
	_ = httpObj.Set("request", func(c goja.FunctionCall) goja.Value { return v.httpRequest(c.Argument(0), "", "") })
	_ = httpObj.Set("get", func(c goja.FunctionCall) goja.Value {
		return v.httpRequest(c.Argument(1), "GET", c.Argument(0).String())
	})
	_ = httpObj.Set("post", func(c goja.FunctionCall) goja.Value {
		return v.httpRequest(c.Argument(1), "POST", c.Argument(0).String())
	})
	_ = ot.Set("http", httpObj)
	_ = ot.Set("crypto", v.cryptoObject())
	_ = ot.Set("encode", v.encodeObject())

	store := rt.NewObject()
	_ = store.Set("get", v.storeGet)
	_ = store.Set("set", v.storeSet)
	_ = store.Set("delete", v.storeDelete)
	_ = ot.Set("store", store)

	settings := rt.NewObject()
	_ = settings.Set("get", v.settingGet)
	_ = ot.Set("settings", settings)

	logObj := rt.NewObject()
	for _, lv := range []string{"debug", "info", "warn"} {
		lv := lv
		_ = logObj.Set(lv, func(c goja.FunctionCall) goja.Value { v.p.log(lv, joinArgs(c.Arguments)); return goja.Undefined() })
	}
	_ = ot.Set("log", logObj)
	console := rt.NewObject()
	for name, lv := range map[string]string{"log": "debug", "debug": "debug", "info": "info", "warn": "warn", "error": "warn"} {
		lv := lv
		_ = console.Set(name, func(c goja.FunctionCall) goja.Value { v.p.log(lv, joinArgs(c.Arguments)); return goja.Undefined() })
	}

	_ = ot.Set("error", func(c goja.FunctionCall) goja.Value {
		return v.newError(c.Argument(0).String(), c.Argument(1).String())
	})
	_ = ot.Set("sleep", v.sleep)

	env := rt.NewObject()
	_ = env.Set("app", v.p.env.AppVersion)
	_ = env.Set("api", APIVersion)
	platform := v.p.env.Platform
	if platform == "" {
		platform = "desktop"
	}
	_ = env.Set("platform", platform)
	_ = ot.Set("env", env)

	freeze, ok := goja.AssertFunction(rt.Get("Object").ToObject(rt).Get("freeze"))
	if !ok {
		return errors.New("no Object.freeze")
	}
	for _, o := range []*goja.Object{httpObj, store, settings, logObj, env, console, ot} {
		if _, err := freeze(goja.Undefined(), o); err != nil {
			return err
		}
	}
	if err := rt.Set("ot", ot); err != nil {
		return err
	}
	return rt.Set("console", console)
}

func joinArgs(args []goja.Value) string {
	parts := make([]string, len(args))
	for i, a := range args {
		parts[i] = a.String()
	}
	return strings.Join(parts, " ")
}

// ---- ot.http ----

type httpOpts struct {
	Method       string            `json:"method"`
	URL          string            `json:"url"`
	Query        json.RawMessage   `json:"query"` // an object; its keys are kept in the order written
	Headers      map[string]string `json:"headers"`
	Body         *string           `json:"body"`
	JSON         json.RawMessage   `json:"json"`
	Form         json.RawMessage   `json:"form"` // an object; encoded in the order written
	ResponseType string            `json:"responseType"`
	Timeout      int64             `json:"timeout"`
}

type httpResult struct {
	status  int
	headers map[string]string
	final   string
	body    []byte
}

func (v *vm) httpRequest(arg goja.Value, method, rawURL string) goja.Value {
	cs := v.cur
	if cs == nil {
		v.throw("ot.http：插件加载（顶层代码）时不能联网")
	}
	var o httpOpts
	if arg != nil && !goja.IsUndefined(arg) && !goja.IsNull(arg) {
		s, err := v.stringify(arg)
		if err != nil {
			v.throw("ot.http：参数不是普通对象")
		}
		if err := json.Unmarshal([]byte(s), &o); err != nil {
			v.throw("ot.http：参数格式不对：%v", err)
		}
	}
	if method != "" {
		o.Method = method
	}
	if rawURL != "" {
		o.URL = rawURL
	}
	req, rtype, timeout, err := v.buildRequest(&o, cs)
	if err != nil {
		v.throw("ot.http：%v", err)
	}
	prom, resolve, reject := v.rt.NewPromise()
	p := v.p
	go func() {
		res, err := p.doHTTP(cs, req, timeout)
		cs.post(func() {
			if err != nil {
				_ = reject(v.newError(CodeNetwork, err.Error()))
				return
			}
			obj, err := v.responseObject(res, rtype)
			if err != nil {
				_ = reject(v.newError(CodeNetwork, err.Error()))
				return
			}
			_ = resolve(obj)
		})
	}()
	return v.rt.ToValue(prom)
}

func (v *vm) buildRequest(o *httpOpts, cs *callState) (*http.Request, string, time.Duration, error) {
	method := strings.ToUpper(o.Method)
	if method == "" {
		method = "GET"
	}
	switch method {
	case "GET", "POST", "PUT", "HEAD":
	default:
		return nil, "", 0, fmt.Errorf("不支持的方法 %s", method)
	}
	u, err := url.Parse(o.URL)
	if err != nil || u.Host == "" {
		return nil, "", 0, fmt.Errorf("url %q 不合格", o.URL)
	}
	if err := v.p.checkURL(u); err != nil {
		return nil, "", 0, err
	}
	if q := strings.TrimSpace(string(o.Query)); q != "" && q != "null" {
		pairs, err := orderedObject(o.Query)
		if err != nil {
			return nil, "", 0, fmt.Errorf("query 必须是对象：%v", err)
		}
		// Keys keep the order the plugin wrote them in: some servers read parameters by position or
		// sign the query string as sent. Keys already in the URL stay first.
		var b strings.Builder
		b.WriteString(u.RawQuery)
		for _, kv := range pairs {
			if b.Len() > 0 {
				b.WriteByte('&')
			}
			b.WriteString(url.QueryEscape(kv.key))
			b.WriteByte('=')
			b.WriteString(url.QueryEscape(scalar(kv.val)))
		}
		u.RawQuery = b.String()
	}
	n := 0
	var body io.Reader
	ctype := ""
	if o.Body != nil {
		n++
		body = strings.NewReader(*o.Body)
	}
	if len(o.JSON) > 0 && string(o.JSON) != "null" {
		n++
		body = bytes.NewReader(o.JSON)
		ctype = "application/json"
	}
	if f := strings.TrimSpace(string(o.Form)); f != "" && f != "null" {
		n++
		pairs, err := orderedObject(o.Form)
		if err != nil {
			return nil, "", 0, fmt.Errorf("form 必须是对象：%v", err)
		}
		parts := make([]string, 0, len(pairs))
		for _, kv := range pairs {
			parts = append(parts, url.QueryEscape(kv.key)+"="+url.QueryEscape(scalar(kv.val)))
		}
		body = strings.NewReader(strings.Join(parts, "&"))
		ctype = "application/x-www-form-urlencoded"
	}
	if n > 1 {
		return nil, "", 0, errors.New("body、json、form 只能给一个")
	}
	if err := validateHeaders(o.Headers); err != nil {
		return nil, "", 0, err
	}
	req, err := http.NewRequestWithContext(cs.ctx, method, u.String(), body)
	if err != nil {
		return nil, "", 0, err
	}
	for k, val := range o.Headers {
		req.Header.Set(k, val)
	}
	if ctype != "" && req.Header.Get("Content-Type") == "" {
		req.Header.Set("Content-Type", ctype)
	}
	rtype := o.ResponseType
	switch rtype {
	case "":
		rtype = "text"
	case "text", "json", "base64":
	default:
		return nil, "", 0, fmt.Errorf("responseType %q 不认识（text / json / base64）", rtype)
	}
	timeout := maxHTTPTimeout
	if o.Timeout > 0 && time.Duration(o.Timeout)*time.Millisecond < timeout {
		timeout = time.Duration(o.Timeout) * time.Millisecond
	}
	return req, rtype, timeout, nil
}

type kv struct {
	key string
	val any
}

// orderedObject decodes a JSON object into key/value pairs in document order.
func orderedObject(raw json.RawMessage) ([]kv, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	t, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if d, ok := t.(json.Delim); !ok || d != '{' {
		return nil, errors.New("not an object")
	}
	var out []kv
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return nil, err
		}
		key, _ := t.(string)
		var v any
		if err := dec.Decode(&v); err != nil {
			return nil, err
		}
		out = append(out, kv{key, v})
	}
	return out, nil
}

func scalar(x any) string {
	switch t := x.(type) {
	case string:
		return t
	case nil:
		return ""
	case float64:
		b, _ := json.Marshal(t)
		return string(b)
	case json.Number:
		return t.String()
	case bool:
		if t {
			return "true"
		}
		return "false"
	default:
		b, _ := json.Marshal(t)
		return string(b)
	}
}

// checkURL: scheme, port and @hosts (PLUGIN-SPEC §4.1). The public-address check happens at dial time.
func (p *Plugin) checkURL(u *url.URL) error {
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("只允许 http / https：%s", u.Scheme)
	}
	if !allowedPorts[u.Port()] {
		return fmt.Errorf("端口 %s 不允许（只能 80 / 443 / 8080 / 8443）", u.Port())
	}
	if !HostAllowed(p.Hosts, u.Hostname()) {
		return fmt.Errorf("%s 不在插件声明的 @hosts 里", u.Hostname())
	}
	return nil
}

func (p *Plugin) httpClient() *http.Client {
	base := p.env.Client
	if base == nil {
		base = netguard.Client(0)
	}
	return &http.Client{
		Transport: base.Transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxRedirects {
				return errors.New("跳转太多次")
			}
			return p.checkURL(req.URL)
		},
	}
}

func (p *Plugin) doHTTP(cs *callState, req *http.Request, timeout time.Duration) (*httpResult, error) {
	select {
	case p.httpSem <- struct{}{}:
	case <-cs.ctx.Done():
		return nil, errors.New("调用已超时")
	}
	defer func() { <-p.httpSem }()
	ctx, cancel := context.WithTimeout(cs.ctx, timeout)
	defer cancel()
	resp, err := p.httpClient().Do(req.WithContext(ctx))
	if err != nil {
		if netguard.IsBlocked(err) {
			return nil, errors.New("目标是本机或内网地址，不允许访问")
		}
		var ue *url.Error
		if errors.As(err, &ue) {
			return nil, fmt.Errorf("%s %s：%v", req.Method, redactURL(req.URL), ue.Err)
		}
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return nil, fmt.Errorf("读取响应失败：%v", err)
	}
	if len(body) > maxResponseBytes {
		return nil, errors.New("响应超过 5 MB")
	}
	h := map[string]string{}
	for k, vals := range resp.Header {
		sep := ", "
		if strings.EqualFold(k, "Set-Cookie") {
			sep = "\n"
		}
		h[strings.ToLower(k)] = strings.Join(vals, sep)
	}
	return &httpResult{status: resp.StatusCode, headers: h, final: resp.Request.URL.String(), body: body}, nil
}

func redactURL(u *url.URL) string { return u.Scheme + "://" + u.Host + u.Path }

func (v *vm) responseObject(r *httpResult, rtype string) (*goja.Object, error) {
	o := v.rt.NewObject()
	_ = o.Set("status", r.status)
	_ = o.Set("ok", r.status >= 200 && r.status < 300)
	_ = o.Set("url", r.final)
	hs := v.rt.NewObject()
	for k, val := range r.headers {
		_ = hs.Set(k, val)
	}
	_ = o.Set("headers", hs)
	switch rtype {
	case "base64":
		_ = o.Set("base64", base64.StdEncoding.EncodeToString(r.body))
	case "json":
		text := string(r.body)
		_ = o.Set("text", text)
		parsed, err := v.parsef(goja.Undefined(), v.rt.ToValue(text))
		switch {
		case err == nil:
			_ = o.Set("json", parsed)
		case r.status >= 200 && r.status < 300:
			return nil, fmt.Errorf("响应不是 JSON（HTTP %d）", r.status)
		}
		// A failed status with a body that is not JSON (Jamendo's 429 is empty) is not a parse
		// failure: `json` stays unset and the plugin still sees status, so it can tell why.
	default:
		if !utf8.Valid(r.body) {
			_ = o.Set("text", strings.ToValidUTF8(string(r.body), "�"))
		} else {
			_ = o.Set("text", string(r.body))
		}
	}
	return o, nil
}

// ---- ot.sleep ----

func (v *vm) sleep(c goja.FunctionCall) goja.Value {
	cs := v.cur
	if cs == nil {
		v.throw("ot.sleep：加载时不能等待")
	}
	d := time.Duration(c.Argument(0).ToInteger()) * time.Millisecond
	if d < 0 {
		d = 0
	}
	if d > maxSleep {
		d = maxSleep
	}
	if r := cs.remaining(); d > r {
		d = r
	}
	prom, resolve, _ := v.rt.NewPromise()
	go func() {
		t := time.NewTimer(d)
		defer t.Stop()
		select {
		case <-t.C:
		case <-cs.ctx.Done():
			return
		}
		cs.post(func() { _ = resolve(goja.Undefined()) })
	}()
	return v.rt.ToValue(prom)
}

// ---- ot.store ----

func (v *vm) storeKey(c goja.FunctionCall) string {
	if v.p.env.KV == nil {
		v.throw("ot.store 不可用")
	}
	k := c.Argument(0).String()
	if k == "" || len(k) > maxStoreKey {
		v.throw("ot.store：键必须是 1～%d 字节的字符串", maxStoreKey)
	}
	return v.p.storePrefix() + k
}

func (p *Plugin) storePrefix() string { return "plugin:" + p.ID + ":" }

func (v *vm) storeGet(c goja.FunctionCall) goja.Value {
	val, ok, err := v.p.env.KV.Get(v.storeKey(c))
	if err != nil {
		v.throw("ot.store.get：%v", err)
	}
	if !ok {
		return goja.Null()
	}
	return v.rt.ToValue(val)
}

func (v *vm) storeSet(c goja.FunctionCall) goja.Value {
	key := v.storeKey(c)
	val := c.Argument(1)
	if goja.IsUndefined(val) || goja.IsNull(val) {
		v.throw("ot.store.set：值必须是字符串，删除请用 ot.store.delete")
	}
	s := val.String()
	if len(s) > maxStoreValue {
		v.throw("ot.store.set：单个值不能超过 64 KB")
	}
	var exp time.Time
	if ttl := c.Argument(2); !goja.IsUndefined(ttl) && !goja.IsNull(ttl) {
		if n := ttl.ToInteger(); n > 0 {
			exp = time.Now().Add(time.Duration(n) * time.Second)
		}
	}
	used, err := v.p.env.KV.PrefixBytes(v.p.storePrefix())
	if err != nil {
		v.throw("ot.store.set：%v", err)
	}
	old, ok, _ := v.p.env.KV.Get(key)
	if ok {
		used -= len(key) + len(old)
	}
	if used+len(key)+len(s) > maxStoreTotal {
		v.throw("ot.store.set：这个插件的存储超过 1 MB")
	}
	if err := v.p.env.KV.Set(key, s, exp); err != nil {
		v.throw("ot.store.set：%v", err)
	}
	return goja.Undefined()
}

func (v *vm) storeDelete(c goja.FunctionCall) goja.Value {
	if err := v.p.env.KV.Delete(v.storeKey(c)); err != nil {
		v.throw("ot.store.delete：%v", err)
	}
	return goja.Undefined()
}

// ---- ot.settings ----

func (v *vm) settingGet(c goja.FunctionCall) goja.Value {
	if v.cur == nil {
		v.throw("ot.settings：加载（顶层代码）时不能读设置项")
	}
	key := c.Argument(0).String()
	for _, s := range v.p.Settings {
		if s.Key != key {
			continue
		}
		if v.p.env.Setting != nil {
			if val, ok := v.p.env.Setting(v.p.ID, key); ok {
				return v.rt.ToValue(val)
			}
		}
		if s.Default != "" {
			return v.rt.ToValue(s.Default)
		}
		if s.Type == "switch" {
			return v.rt.ToValue("false")
		}
		return v.rt.ToValue("")
	}
	v.throw("ot.settings：没有声明设置项 %q", key)
	return nil
}
