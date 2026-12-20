// Package mcpbridge is the stdio half of OpenTone's MCP server and the `mcp`
// subcommand that writes the entry into client configs.
// It forwards one JSON-RPC message per line to the running sidecar and
// writes nothing to stdout except protocol messages (setup flags print text).
package mcpbridge

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/yaw0110/opentone/sidecar/internal/clientsetup"
	"github.com/yaw0110/opentone/sidecar/internal/config"
	"github.com/yaw0110/opentone/sidecar/internal/version"
)

// NotRunningText is what a client sees when OpenTone is closed or the switch is off.
const NotRunningText = "OpenTone 没有运行，或没有在设置里打开『允许外部 agent』"

// NotRespondingText is a timeout. The process is up; this call did not finish.
const NotRespondingText = "OpenTone 没有响应"

// HTTPTimeout stays above the longest agentOpTimeout. playlist.delete waits
// 70s for the in-window confirm; a shorter client timeout cancels that request and
// the bridge reports the app as not running after the UI has already applied the click.
// The CLI uses the same budget.
const HTTPTimeout = 100 * time.Second

type runtimeFile struct {
	URL   string `json:"url"`
	Token string `json:"token"`
	PID   int    `json:"pid"`
}

// Main is `opentone-sidecar mcp`.
func Main(args []string) int {
	return runMain(args, os.Stdin, os.Stdout, os.Stderr)
}

func runMain(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("mcp", flag.ContinueOnError)
	fs.SetOutput(stderr)
	cfg := fs.String("config", "", "config.toml path")
	install := fs.String("install", "", "write the MCP entry into this client's config (claude-desktop, cursor, workbuddy)")
	uninstall := fs.String("uninstall", "", "remove the MCP entry from this client's config (claude-desktop, cursor, workbuddy)")
	printSnippet := fs.String("print", "", "print this client's MCP snippet (claude-desktop, cursor, workbuddy)")
	configPath := fs.String("config-path", "", "override the target client config path")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	actions := 0
	for _, v := range []string{*install, *uninstall, *printSnippet} {
		if v != "" {
			actions++
		}
	}
	if actions > 1 {
		fmt.Fprintln(stderr, "--install、--uninstall、--print 只能选一个")
		return 2
	}
	if actions == 1 {
		return runSetup(*install, *uninstall, *printSnippet, *configPath, *cfg, stdout, stderr)
	}
	return Run(stdin, stdout, stderr, *cfg)
}

// runSetup handles `mcp --install|--uninstall|--print <client>`.
func runSetup(install, uninstall, printSnippet, targetPath, configPath string, stdout, stderr io.Writer) int {
	client := install
	if uninstall != "" {
		client = uninstall
	}
	if printSnippet != "" {
		client = printSnippet
	}
	target, ok := clientsetup.Lookup(client)
	if !ok {
		fmt.Fprintf(stderr, "不支持的客户端 %s，目前只支持 claude-desktop、cursor、workbuddy\n", client)
		return 2
	}
	args := []string{"mcp"}
	if configPath != "" && filepath.Clean(configPath) != filepath.Clean(config.DefaultConfigPath()) {
		args = append(args, "--config", configPath)
	}
	command := clientsetup.SidecarCommand()
	if printSnippet != "" {
		fmt.Fprintln(stdout, target.Snippet(command, args))
		return 0
	}
	path := targetPath
	if path == "" {
		p, err := target.Path()
		if err != nil {
			fmt.Fprintln(stderr, err.Error())
			return 1
		}
		path = p
	}
	if install != "" {
		res, err := target.Install(command, args, path)
		if err != nil {
			fmt.Fprintln(stderr, err.Error())
			return 1
		}
		fmt.Fprintln(stdout, describeResultFor(target, res))
		return 0
	}
	res, err := target.Uninstall(path)
	if err != nil {
		fmt.Fprintln(stderr, err.Error())
		return 1
	}
	fmt.Fprintln(stdout, describeResultFor(target, res))
	return 0
}

// describeResultFor prints one install/uninstall result. The hints after it are the
// target client's own: how to pick the entry up (a client that reads its config only
// at startup needs a restart), and what to do when its config keeps the entry switched
// off. Clients other than WorkBuddy never get WorkBuddy's wording.
func describeResultFor(target clientsetup.Client, res clientsetup.Result) string {
	var text string
	switch res.Status {
	case clientsetup.StatusCreated:
		text = "文件不存在，已新建 " + res.Path
	case clientsetup.StatusAdded:
		text = "已写入 " + res.Path
	case clientsetup.StatusUpdated:
		text = "已存在同名条目，已更新"
	case clientsetup.StatusUnchanged:
		text = "已存在同名条目，内容已是最新"
	case clientsetup.StatusRemoved:
		text = "已移除 " + res.Path + " 里的 opentone"
	case clientsetup.StatusAbsent:
		text = res.Path + " 里没有 opentone"
	}
	if res.Backup != "" {
		text += "（原文件已备份为 " + res.Backup + "）"
	}
	if target.ID == "" {
		return text
	}
	text += "\n在 " + target.Name + " 里重新连接这个 MCP 服务（改完配置要重连，否则拿不到最新的工具目录）。"
	if target.Restart {
		text += clientsetup.RestartNote
	}
	if res.Disabled {
		text += "\n" + target.OffNoteText()
	}
	return text
}

// session is one MCP client session: one bridge process per stdio connection. It remembers
// whether this session's initialize declared the MCP Apps UI extension so every /mcp POST of
// the session can carry the answer in a header. Nothing is shared between sessions.
type session struct {
	ui bool
}

// noteInitialize reads an initialize request and records whether this session's client declares
// the MCP Apps UI extension (mime text/html;profile=mcp-app). A later initialize without the
// extension clears it: the capability belongs to the session that declared it, not to an earlier
// one.
func (s *session) noteInitialize(line []byte) {
	var msg struct {
		Params json.RawMessage `json:"params"`
	}
	if json.Unmarshal(line, &msg) != nil {
		s.ui = false
		return
	}
	s.ui = version.DeclaresUI(msg.Params)
}

// Run reads JSON-RPC lines from stdin until EOF and exits 0.
func Run(stdin io.Reader, stdout, stderr io.Writer, configPath string) int {
	sc := bufio.NewScanner(stdin)
	sc.Buffer(make([]byte, 0, 64*1024), 4<<20)
	client := &http.Client{Timeout: HTTPTimeout}
	sess := &session{}
	for sc.Scan() {
		line := append([]byte(nil), bytes.TrimSpace(sc.Bytes())...)
		if len(line) == 0 {
			continue
		}
		handleLine(client, stdout, stderr, configPath, sess, line)
	}
	if err := sc.Err(); err != nil {
		fmt.Fprintf(stderr, "mcp: %v\n", err)
		return 1
	}
	return 0
}

func handleLine(client *http.Client, stdout, stderr io.Writer, configPath string, sess *session, line []byte) {
	if line[0] == '[' {
		_ = writeLine(stdout, rpcErr(nil, -32600, "batch requests are not supported"))
		return
	}
	id, method, hasID, bad := messageID(line)
	if bad {
		_ = writeLine(stdout, rpcErr(nil, -32700, "parse error"))
		return
	}
	if method == "initialize" {
		sess.noteInitialize(line)
	}
	body, silent, err := postMCP(client, configPath, line, sess.ui)
	if silent {
		return
	}
	if err != nil {
		fmt.Fprintf(stderr, "mcp: %s\n", err.Error())
		if !hasID {
			return
		}
		text := NotRunningText
		if isTimeout(err) {
			text = NotRespondingText
		}
		_ = writeLine(stdout, fallback(method, id, line, text, sess.ui))
		return
	}
	_ = writeLine(stdout, body)
}

func postMCP(client *http.Client, configPath string, line []byte, ui bool) ([]byte, bool, error) {
	rt, err := readRuntime(configPath)
	if err != nil {
		return nil, false, errors.New("runtime file unavailable")
	}
	if !pidAlive(rt.PID) {
		return nil, false, errors.New("opentone is not running")
	}
	req, err := http.NewRequest(http.MethodPost, strings.TrimRight(rt.URL, "/")+"/mcp", bytes.NewReader(line))
	if err != nil {
		return nil, false, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("X-Token", rt.Token)
	if ui {
		req.Header.Set(version.UIHeader, "1")
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, false, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, false, err
	}
	switch resp.StatusCode {
	case http.StatusAccepted:
		return nil, true, nil
	case http.StatusOK:
		return body, false, nil
	case http.StatusForbidden:
		if bytes.Contains(body, []byte(`"mcp_disabled"`)) {
			return nil, false, errors.New("mcp disabled")
		}
		return nil, false, errors.New("forbidden")
	default:
		return nil, false, fmt.Errorf("http %d", resp.StatusCode)
	}
}

func readRuntime(configPath string) (runtimeFile, error) {
	var rt runtimeFile
	if configPath == "" {
		configPath = config.DefaultConfigPath()
	}
	data, err := os.ReadFile(filepath.Join(filepath.Dir(configPath), "mcp-runtime.json"))
	if err != nil {
		return rt, err
	}
	if err := json.Unmarshal(data, &rt); err != nil {
		return rt, err
	}
	if rt.URL == "" || rt.Token == "" || rt.PID <= 0 {
		return rt, errors.New("incomplete runtime file")
	}
	return rt, nil
}

// ReadRuntime loads the sidecar address from mcp-runtime.json next to config.
// An empty configPath uses the default config path. The CLI uses the same file as the bridge.
func ReadRuntime(configPath string) (url, token string, pid int, err error) {
	rt, err := readRuntime(configPath)
	if err != nil {
		return "", "", 0, err
	}
	return rt.URL, rt.Token, rt.PID, nil
}

// PidAlive reports whether pid is still a process.
func PidAlive(pid int) bool { return pidAlive(pid) }

func isTimeout(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, os.ErrDeadlineExceeded) {
		return true
	}
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

func fallback(method string, id json.RawMessage, line []byte, text string, ui bool) []byte {
	switch method {
	case "initialize":
		var head struct {
			Params struct {
				ProtocolVersion string `json:"protocolVersion"`
			} `json:"params"`
		}
		_ = json.Unmarshal(line, &head)
		b, _ := rpcResult(id, version.InitializeResult(head.Params.ProtocolVersion, ui))
		return b
	case "tools/list":
		b, _ := rpcResult(id, map[string]any{"tools": []any{}})
		return b
	case "tools/call":
		b, _ := rpcResult(id, map[string]any{
			"content": []map[string]any{{"type": "text", "text": text}},
			"isError": true,
		})
		return b
	case "resources/list":
		b, _ := rpcResult(id, map[string]any{"resources": []any{}})
		return b
	case "resources/templates/list":
		b, _ := rpcResult(id, map[string]any{"resourceTemplates": []any{}})
		return b
	case "ping":
		b, _ := rpcResult(id, map[string]any{})
		return b
	default:
		return rpcErr(id, -32603, text)
	}
}

func messageID(line []byte) (id json.RawMessage, method string, hasID, bad bool) {
	var head map[string]json.RawMessage
	if json.Unmarshal(line, &head) != nil {
		return nil, "", false, true
	}
	raw, ok := head["id"]
	if ok {
		id = raw
		hasID = true
	}
	if m, ok := head["method"]; ok {
		_ = json.Unmarshal(m, &method)
	}
	return id, method, hasID, false
}

func rpcResult(id json.RawMessage, result any) ([]byte, error) {
	res, err := json.Marshal(result)
	if err != nil {
		return nil, err
	}
	return rpcWrap(id, "result", res), nil
}

func rpcErr(id json.RawMessage, code int, msg string) []byte {
	errObj, _ := json.Marshal(map[string]any{"code": code, "message": msg})
	return rpcWrap(id, "error", errObj)
}

func rpcWrap(id json.RawMessage, field string, payload []byte) []byte {
	if len(bytes.TrimSpace(id)) == 0 {
		id = []byte("null")
	}
	var buf bytes.Buffer
	buf.WriteString(`{"jsonrpc":"2.0","id":`)
	buf.Write(id)
	buf.WriteString(`,"`)
	buf.WriteString(field)
	buf.WriteString(`":`)
	buf.Write(payload)
	buf.WriteByte('}')
	return buf.Bytes()
}

func writeLine(w io.Writer, payload []byte) error {
	payload = bytes.TrimSpace(payload)
	if len(payload) == 0 {
		return nil
	}
	var buf bytes.Buffer
	if json.Compact(&buf, payload) == nil {
		payload = buf.Bytes()
	}
	payload = append(append([]byte(nil), payload...), '\n')
	_, err := w.Write(payload)
	return err
}
