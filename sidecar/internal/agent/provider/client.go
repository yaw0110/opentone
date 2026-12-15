package provider

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"
)

var noPromptCacheKey sync.Map // endpoint URL → struct{}; set after 400 on prompt_cache_key

// DefaultIdle is how long the client waits for the next byte (connect, headers,
// or the next stream line) before giving up. Reasoning models can be quiet for a while.
const DefaultIdle = 90 * time.Second

// Client calls one OpenAI-compatible endpoint.
type Client struct {
	BaseURL string
	APIKey  string
	Model   string
	HTTP    *http.Client  // nil = a client without overall timeout
	Idle    time.Duration // 0 = DefaultIdle
	Logf    func(format string, args ...any)
}

var errIdle = errors.New("model idle timeout")

func (c *Client) logf(format string, args ...any) {
	msg := c.redact(fmtSprintf(format, args...))
	if c.Logf != nil {
		c.Logf("%s", msg)
		return
	}
	log.Print(msg)
}

// redact removes the key from anything about to be logged, in case an upstream echoes it.
func (c *Client) redact(s string) string {
	if k := strings.TrimSpace(c.APIKey); len(k) >= 4 {
		s = strings.ReplaceAll(s, k, "***")
	}
	return s
}

// Endpoint is {baseURL}/chat/completions; a trailing slash on baseURL is fine.
func (c *Client) Endpoint() string {
	return strings.TrimRight(strings.TrimSpace(c.BaseURL), "/") + "/chat/completions"
}

type wireRequest struct {
	Model          string         `json:"model"`
	Messages       []Message      `json:"messages"`
	Stream         bool           `json:"stream"`
	StreamOptions  map[string]any `json:"stream_options,omitempty"`
	Tools          []ToolDef      `json:"tools,omitempty"`
	ToolChoice     any            `json:"tool_choice,omitempty"`
	MaxTokens      int            `json:"max_tokens,omitempty"`
	PromptCacheKey string         `json:"prompt_cache_key,omitempty"`
}

type wireChunk struct {
	Choices []struct {
		Index int `json:"index"`
		Delta struct {
			Content   *string `json:"content"`
			ToolCalls []struct {
				Index    *int   `json:"index"`
				ID       string `json:"id"`
				Type     string `json:"type"`
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
			// reasoning_content and other vendor fields are ignored by not declaring them.
		} `json:"delta"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
	Usage *Usage          `json:"usage"`
	Error json.RawMessage `json:"error"`
}

// Chat runs one streamed round. onText gets text deltas as they arrive.
// A cancelled ctx returns ctx.Err() unchanged; every other failure is an *Error.
func (c *Client) Chat(ctx context.Context, req Request, onText func(string)) (*Response, error) {
	if strings.TrimSpace(c.BaseURL) == "" || strings.TrimSpace(c.Model) == "" {
		return nil, ErrNotConfigured()
	}
	msgs := req.Messages
	if msgs == nil {
		msgs = []Message{}
	}
	cacheKey := strings.TrimSpace(req.PromptCacheKey)
	if _, off := noPromptCacheKey.Load(c.Endpoint()); off {
		cacheKey = ""
	}
	idle := c.Idle
	if idle <= 0 {
		idle = DefaultIdle
	}
	for {
		wire := wireRequest{
			Model: c.Model, Messages: msgs, Stream: true,
			StreamOptions: map[string]any{"include_usage": true},
			Tools:         req.Tools, MaxTokens: req.MaxTokens, PromptCacheKey: cacheKey,
		}
		if tc := strings.TrimSpace(req.ToolChoice); tc != "" {
			wire.ToolChoice = tc
		}
		body, err := json.Marshal(wire)
		if err != nil {
			return nil, errBadStream()
		}
		rctx, cancel := context.WithCancelCause(ctx)
		timer := time.AfterFunc(idle, func() { cancel(errIdle) })
		resp, err := c.postChat(ctx, rctx, body, cacheKey)
		if errors.Is(err, errRetryNoCacheKey) {
			cancel(nil)
			timer.Stop()
			cacheKey = ""
			continue
		}
		if err != nil {
			cancel(nil)
			timer.Stop()
			return nil, err
		}
		defer resp.Body.Close()
		defer cancel(nil)
		defer timer.Stop()
		timer.Reset(idle)
		return c.readStream(ctx, rctx, resp.Body, timer, idle, onText)
	}
}

func (c *Client) postChat(parent, ctx context.Context, body []byte, cacheKey string) (*http.Response, error) {
	hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.Endpoint(), bytes.NewReader(body))
	if err != nil {
		c.logf("agent model: bad endpoint: %v", err)
		return nil, &Error{Code: CodeUnreachable, Message: "接口地址无效", Hint: "请填写完整地址，例如 https://api.deepseek.com"}
	}
	hreq.Header.Set("Content-Type", "application/json")
	hreq.Header.Set("Accept", "text/event-stream")
	if k := strings.TrimSpace(c.APIKey); k != "" {
		hreq.Header.Set("Authorization", "Bearer "+k)
	}
	hc := c.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}
	resp, err := hc.Do(hreq)
	if err != nil {
		return nil, c.transportErr(parent, ctx, err)
	}
	if resp.StatusCode/100 != 2 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		resp.Body.Close()
		if cacheKey != "" && resp.StatusCode == 400 && rejectsPromptCacheKey(raw) {
			noPromptCacheKey.Store(c.Endpoint(), struct{}{})
			c.logf("agent model: %s: prompt_cache_key rejected, retrying without", c.Endpoint())
			return nil, errRetryNoCacheKey
		}
		c.logf("agent model: %s: status %d: %s", c.Endpoint(), resp.StatusCode, oneLine(raw))
		return nil, errFor(resp.StatusCode, string(raw))
	}
	return resp, nil
}

var errRetryNoCacheKey = errors.New("retry without prompt_cache_key")

func rejectsPromptCacheKey(body []byte) bool {
	s := strings.ToLower(string(body))
	return strings.Contains(s, "prompt_cache_key") ||
		(strings.Contains(s, "unknown") && strings.Contains(s, "parameter")) ||
		(strings.Contains(s, "unrecognized") && strings.Contains(s, "parameter"))
}

func (c *Client) transportErr(parent, rctx context.Context, err error) error {
	if parent.Err() != nil {
		return parent.Err()
	}
	if errors.Is(context.Cause(rctx), errIdle) {
		c.logf("agent model: %s: timed out", c.Endpoint())
	} else {
		c.logf("agent model: %s: %v", c.Endpoint(), err)
	}
	return errUnreachable()
}

type callAcc struct {
	id, name string
	args     strings.Builder
}

func (c *Client) readStream(parent, rctx context.Context, body io.Reader, timer *time.Timer, idle time.Duration, onText func(string)) (*Response, error) {
	sc := bufio.NewScanner(body)
	sc.Buffer(make([]byte, 64*1024), 8<<20)
	var (
		text     strings.Builder
		calls    []*callAcc
		badIndex = map[int]bool{}
		out      Response
		finished bool
		done     bool
		sawData  bool
	)
	for sc.Scan() {
		timer.Reset(idle)
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, ":") {
			continue
		}
		if !strings.HasPrefix(line, "data:") {
			continue // event:, id:, retry: are not used by these APIs
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "[DONE]" {
			done = true
			break
		}
		var ch wireChunk
		if err := json.Unmarshal([]byte(data), &ch); err != nil {
			c.logf("agent model: bad stream line: %s", oneLine([]byte(data)))
			return nil, errBadStream()
		}
		sawData = true
		if len(ch.Error) > 0 && string(ch.Error) != "null" {
			c.logf("agent model: error in stream: %s", oneLine(ch.Error))
			return nil, errInStream(string(ch.Error))
		}
		if ch.Usage != nil {
			out.Usage = ch.Usage
		} else if u := usageFromChunk([]byte(data)); u != nil {
			out.Usage = u
		}
		for _, choice := range ch.Choices {
			if choice.Index != 0 {
				continue // n=1 is all we ask for
			}
			if d := choice.Delta.Content; d != nil && *d != "" {
				text.WriteString(*d)
				if onText != nil {
					onText(*d)
				}
			}
			for _, tc := range choice.Delta.ToolCalls {
				acc := pickCall(&calls, tc.Index, tc.ID)
				if acc == nil {
					// An index outside 0..maxCallIndex is a broken stream: drop that
					// call, log it once, keep the rest (F2).
					if !badIndex[*tc.Index] {
						badIndex[*tc.Index] = true
						c.logf("agent model: %s: tool_call index %d out of range, dropped", c.Endpoint(), *tc.Index)
					}
					continue
				}
				if tc.ID != "" && acc.id == "" {
					acc.id = tc.ID
				}
				if n := tc.Function.Name; n != "" && n != acc.name {
					acc.name += n
				}
				acc.args.WriteString(tc.Function.Arguments)
			}
			if choice.FinishReason != nil && *choice.FinishReason != "" {
				out.FinishReason = *choice.FinishReason
				finished = true
			}
		}
	}
	if err := sc.Err(); err != nil {
		if parent.Err() != nil {
			return nil, parent.Err()
		}
		if errors.Is(context.Cause(rctx), errIdle) {
			c.logf("agent model: %s: stream idle timeout", c.Endpoint())
			return nil, errUnreachable()
		}
		c.logf("agent model: %s: stream read: %v", c.Endpoint(), err)
		return nil, errBroken()
	}
	if parent.Err() != nil {
		return nil, parent.Err()
	}
	if !done && !finished {
		if !sawData {
			return nil, errBadStream()
		}
		return nil, errBroken()
	}
	out.Content = text.String()
	for _, acc := range calls {
		if acc.name == "" {
			continue
		}
		id := acc.id
		if id == "" {
			id = newCallID()
		}
		args := strings.TrimSpace(acc.args.String())
		if args == "" {
			args = "{}"
		}
		out.ToolCalls = append(out.ToolCalls, ToolCall{ID: id, Type: "function", Function: FunctionCall{Name: acc.name, Arguments: args}})
	}
	return &out, nil
}

// maxCallIndex is the largest tool_call index a stream may use (F2).
const maxCallIndex = 64

// pickCall finds the accumulator for a streamed tool call fragment. Fragments are
// keyed by index; a vendor that omits index continues the last call unless the
// fragment brings a new id.
//
// An index outside 0..maxCallIndex returns nil: the slice is never grown to a
// size the vendor picks.
func pickCall(calls *[]*callAcc, index *int, id string) *callAcc {
	list := *calls
	if index != nil {
		if *index < 0 || *index > maxCallIndex {
			return nil
		}
		for len(list) <= *index {
			list = append(list, &callAcc{})
		}
		*calls = list
		return list[*index]
	}
	if len(list) == 0 || (id != "" && list[len(list)-1].id != "" && list[len(list)-1].id != id) {
		list = append(list, &callAcc{})
		*calls = list
	}
	return list[len(list)-1]
}

func newCallID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return "call_" + hex.EncodeToString(b)
}

func oneLine(b []byte) string {
	s := strings.Join(strings.Fields(string(b)), " ")
	if len(s) > 500 {
		s = s[:500] + "…"
	}
	return s
}

func fmtSprintf(format string, args ...any) string { return fmt.Sprintf(format, args...) }
