// Package cli is `opentone-sidecar tools` and `opentone-sidecar tool`.
// It finds the running sidecar the same way the MCP bridge does, then calls
// GET /api/tools?source=cli and POST /api/tools/call. It never sends Origin.
package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"

	"github.com/yaw0110/opentone/sidecar/internal/mcpbridge"
	"github.com/yaw0110/opentone/sidecar/internal/tools"
)

const (
	exitOK    = 0
	exitTool  = 1
	exitUsage = 2
	exitDown  = 3
)

const usageText = `用法：
  opentone-sidecar tools [--json] [--config 路径]
  opentone-sidecar tool <名称> [--json] [--config 路径] [key=value ...] [--args '<json>']
  opentone-sidecar tool <名称> --help`

// Main is the process entry for the tools and tool subcommands.
func Main(args []string) int {
	return Run(args, os.Stdout, os.Stderr)
}

// Run executes one CLI invocation. args[0] is "tools" or "tool", not the executable name.
func Run(args []string, stdout, stderr io.Writer) int {
	p, err := parse(args)
	if err != nil {
		fmt.Fprintln(stderr, err.Error())
		fmt.Fprintln(stderr, usageText)
		return exitUsage
	}
	if p.help && (p.cmd == "tools" || p.name == "") {
		fmt.Fprintln(stdout, usageText)
		return exitOK
	}
	url, token, code := openRuntime(p.config, stderr)
	if code != 0 {
		return code
	}
	c := &client{
		base:  url,
		token: token,
		hc:    &http.Client{Timeout: mcpbridge.HTTPTimeout},
	}
	if p.cmd == "tools" {
		return c.list(p.asJSON, stdout, stderr)
	}
	return c.call(p, stdout, stderr)
}

type parsed struct {
	cmd      string
	name     string
	asJSON   bool
	help     bool
	config   string
	argsJSON string
	hasArgs  bool
	kvs      []string
}

func parse(args []string) (*parsed, error) {
	if len(args) == 0 {
		return nil, errors.New("请指定 tools 或 tool")
	}
	p := &parsed{cmd: args[0]}
	if p.cmd != "tools" && p.cmd != "tool" {
		return nil, fmt.Errorf("未知命令 %s", p.cmd)
	}
	rest := args[1:]
	for i := 0; i < len(rest); i++ {
		a := rest[i]
		switch {
		case a == "--json":
			p.asJSON = true
		case a == "--help" || a == "-h":
			p.help = true
		case a == "--config" || a == "--args":
			if i+1 >= len(rest) {
				return nil, fmt.Errorf("%s 缺少取值", a)
			}
			i++
			if a == "--config" {
				p.config = rest[i]
			} else {
				p.argsJSON = rest[i]
				p.hasArgs = true
			}
		case strings.HasPrefix(a, "--config="):
			p.config = strings.TrimPrefix(a, "--config=")
		case strings.HasPrefix(a, "--args="):
			p.argsJSON = strings.TrimPrefix(a, "--args=")
			p.hasArgs = true
		case strings.HasPrefix(a, "-"):
			return nil, fmt.Errorf("未知参数 %s", a)
		default:
			if p.cmd == "tools" {
				return nil, fmt.Errorf("tools 不接受参数 %s", a)
			}
			if p.name == "" {
				p.name = a
			} else {
				p.kvs = append(p.kvs, a)
			}
		}
	}
	if p.cmd == "tool" && p.name == "" && !p.help {
		return nil, errors.New("请指定工具名")
	}
	return p, nil
}

func openRuntime(configPath string, stderr io.Writer) (string, string, int) {
	url, token, pid, err := mcpbridge.ReadRuntime(configPath)
	if err != nil || !mcpbridge.PidAlive(pid) {
		fmt.Fprintln(stderr, mcpbridge.NotRunningText)
		return "", "", exitDown
	}
	return strings.TrimRight(url, "/"), token, 0
}

type client struct {
	base  string
	token string
	hc    *http.Client
}

type toolInfo struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Schema      map[string]any `json:"schema"`
	Risk        string         `json:"risk"`
}

type envelope struct {
	OK     bool             `json:"ok"`
	Result json.RawMessage  `json:"result"`
	Tools  json.RawMessage  `json:"tools"`
	Error  *tools.ToolError `json:"error"`
}

func (c *client) list(asJSON bool, stdout, stderr io.Writer) int {
	body, status, err := c.do(http.MethodGet, "/api/tools?source=cli", nil)
	if err != nil {
		return reportTransport(err, stderr)
	}
	if status != http.StatusOK {
		return reportStatus(status, body, asJSON, stdout, stderr)
	}
	if asJSON {
		writeRaw(stdout, body)
		return exitOK
	}
	env, err := decodeEnv(body)
	if err != nil || !env.OK {
		return reportStatus(status, body, false, stdout, stderr)
	}
	var list []toolInfo
	if len(env.Tools) > 0 {
		if json.Unmarshal(env.Tools, &list) != nil {
			fmt.Fprintln(stderr, "OpenTone 返回了无法识别的内容")
			return exitTool
		}
	}
	fmt.Fprint(stdout, formatTools(list))
	return exitOK
}

func (c *client) call(p *parsed, stdout, stderr io.Writer) int {
	body, status, err := c.do(http.MethodGet, "/api/tools?source=cli", nil)
	if err != nil {
		return reportTransport(err, stderr)
	}
	if status != http.StatusOK {
		return reportStatus(status, body, p.asJSON, stdout, stderr)
	}
	env, err := decodeEnv(body)
	if err != nil || !env.OK {
		return reportStatus(status, body, false, stdout, stderr)
	}
	var list []toolInfo
	if len(env.Tools) > 0 && json.Unmarshal(env.Tools, &list) != nil {
		fmt.Fprintln(stderr, "OpenTone 返回了无法识别的内容")
		return exitTool
	}
	info, found := findTool(list, p.name)
	if p.help {
		if !found {
			fmt.Fprintf(stderr, "没有这个工具：%s，先列出可用工具\n", p.name)
			return exitTool
		}
		fmt.Fprint(stdout, formatHelp(info))
		return exitOK
	}
	var base map[string]any
	if p.hasArgs {
		base, err = parseArgsJSON(p.argsJSON)
		if err != nil {
			fmt.Fprintln(stderr, err.Error())
			return exitUsage
		}
	}
	var schema map[string]any
	if found {
		schema = info.Schema
	}
	args, err := mergeArgs(schema, base, p.kvs)
	if err != nil {
		fmt.Fprintln(stderr, err.Error())
		return exitUsage
	}
	payload, err := json.Marshal(map[string]any{
		"name":      p.name,
		"arguments": args,
		"source":    "cli",
	})
	if err != nil {
		fmt.Fprintln(stderr, "参数无法编码")
		return exitUsage
	}
	body, status, err = c.do(http.MethodPost, "/api/tools/call", payload)
	if err != nil {
		return reportTransport(err, stderr)
	}
	if status != http.StatusOK {
		return reportStatus(status, body, p.asJSON, stdout, stderr)
	}
	return presentCall(body, p.asJSON, stdout, stderr)
}

func presentCall(body []byte, asJSON bool, stdout, stderr io.Writer) int {
	env, err := decodeEnv(body)
	if err != nil {
		fmt.Fprintln(stderr, "OpenTone 返回了无法识别的内容")
		return exitTool
	}
	if !env.OK || env.Error != nil {
		if asJSON {
			writeRaw(stdout, body)
		} else if env.Error != nil {
			fmt.Fprintln(stderr, env.Error.Text())
		} else {
			fmt.Fprintln(stderr, "操作没有完成，请稍后重试")
		}
		return exitTool
	}
	if asJSON {
		writeRaw(stdout, body)
		return exitOK
	}
	var v any
	if len(bytes.TrimSpace(env.Result)) > 0 && string(bytes.TrimSpace(env.Result)) != "null" {
		if json.Unmarshal(env.Result, &v) != nil {
			fmt.Fprintln(stderr, "OpenTone 返回了无法识别的内容")
			return exitTool
		}
	}
	fmt.Fprint(stdout, formatResult(v))
	return exitOK
}

func findTool(list []toolInfo, name string) (toolInfo, bool) {
	for _, t := range list {
		if t.Name == name {
			return t, true
		}
	}
	return toolInfo{}, false
}

func (c *client) do(method, path string, payload []byte) ([]byte, int, error) {
	var rdr io.Reader
	if payload != nil {
		rdr = bytes.NewReader(payload)
	}
	req, err := http.NewRequest(method, c.base+path, rdr)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("X-Token", c.token)
	req.Header.Set("Accept", "application/json")
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, resp.StatusCode, err
	}
	return body, resp.StatusCode, nil
}

func decodeEnv(body []byte) (envelope, error) {
	var env envelope
	if json.Unmarshal(body, &env) != nil {
		return env, errors.New("bad json")
	}
	return env, nil
}

func reportStatus(status int, body []byte, asJSON bool, stdout, stderr io.Writer) int {
	switch status {
	case http.StatusUnauthorized:
		fmt.Fprintln(stderr, mcpbridge.NotRunningText)
		return exitDown
	}
	env, err := decodeEnv(body)
	if err == nil && env.Error != nil {
		if asJSON {
			writeRaw(stdout, body)
		} else {
			fmt.Fprintln(stderr, env.Error.Text())
		}
		return exitTool
	}
	fmt.Fprintln(stderr, "OpenTone 没有完成这次调用")
	return exitTool
}

func reportTransport(err error, stderr io.Writer) int {
	if isTimeout(err) {
		fmt.Fprintln(stderr, mcpbridge.NotRespondingText)
		return exitTool
	}
	fmt.Fprintln(stderr, mcpbridge.NotRunningText)
	return exitDown
}

func isTimeout(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, os.ErrDeadlineExceeded) {
		return true
	}
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

func writeRaw(w io.Writer, body []byte) {
	body = bytes.TrimSpace(body)
	body = append(body, '\n')
	_, _ = w.Write(body)
}

func parseArgsJSON(s string) (map[string]any, error) {
	var v any
	if json.Unmarshal([]byte(s), &v) != nil {
		return nil, errors.New("--args 不是 JSON")
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, errors.New("--args 必须是 JSON 对象")
	}
	return m, nil
}

// mergeArgs starts from the --args object, then key=value overwrites by schema type.
func mergeArgs(schema map[string]any, base map[string]any, kvs []string) (map[string]any, error) {
	out := map[string]any{}
	for k, v := range base {
		out[k] = v
	}
	var props map[string]any
	if schema != nil {
		props, _ = schema["properties"].(map[string]any)
	}
	for _, kv := range kvs {
		key, val, ok := splitKV(kv)
		if !ok {
			return nil, fmt.Errorf("参数要写成 key=value：%s", kv)
		}
		var prop map[string]any
		if props != nil {
			prop, _ = props[key].(map[string]any)
		}
		conv, err := convert(key, prop, val)
		if err != nil {
			return nil, err
		}
		out[key] = conv
	}
	return out, nil
}

func splitKV(s string) (string, string, bool) {
	i := strings.IndexByte(s, '=')
	if i <= 0 {
		return "", "", false
	}
	return s[:i], s[i+1:], true
}

func convert(key string, prop map[string]any, val string) (any, error) {
	if prop == nil {
		return val, nil
	}
	typ, _ := prop["type"].(string)
	switch typ {
	case "", "string":
		return val, nil
	case "integer":
		n, err := strconv.ParseInt(val, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("%s 不是整数", key)
		}
		return n, nil
	case "number":
		n, err := strconv.ParseFloat(val, 64)
		if err != nil {
			return nil, fmt.Errorf("%s 不是数字", key)
		}
		return n, nil
	case "boolean":
		switch strings.ToLower(val) {
		case "true":
			return true, nil
		case "false":
			return false, nil
		default:
			return nil, fmt.Errorf("%s 不是布尔值（true 或 false）", key)
		}
	case "array":
		return convertArray(key, prop, val)
	case "object":
		return nil, fmt.Errorf("%s 不能写成 key=value，请用 --args", key)
	default:
		return val, nil
	}
}

func convertArray(key string, prop map[string]any, val string) (any, error) {
	items, _ := prop["items"].(map[string]any)
	parts := strings.Split(val, ",")
	out := make([]any, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		v, err := convert(key, items, p)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}
