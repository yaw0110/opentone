// Package agent is the in-app music agent: it runs the model loop over the tool
// registry, stores conversations, and handles approval and cancellation. HTTP
// lives in internal/api; this package knows nothing about it.
package agent

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"runtime/debug"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/yaw0110/opentone/sidecar/internal/agent/provider"
	"github.com/yaw0110/opentone/sidecar/internal/store"
	"github.com/yaw0110/opentone/sidecar/internal/tools"
)

// Defaults. Runtime fields can override them (tests); agent.toml can override
// the step limits (maxRounds, maxCallsPerRound, maxCalls).
//
// A round is one model reply; DeepSeek and others send several tool calls in
// one reply, so the turn is limited by rounds, not by calls. Past the last
// round the model still gets one wrap-up round offering only WrapUpTool, so
// the songs it found still reach the user as a list card.
const (
	DefaultMaxRounds        = 8
	DefaultMaxCallsPerRound = 12
	DefaultMaxCalls         = 60
	DefaultApprovalTimeout  = 5 * time.Minute
	// DefaultMaxTurns: turns running at once across all sessions (F4);
	// agent.toml's maxTurns overrides it.
	DefaultMaxTurns = 3
	// WrapUpTool is the one tool offered in the wrap-up round.
	WrapUpTool = "show_songs"
	// BigDownload: download_songs with more songs than this asks even in auto mode.
	BigDownload = 10
	titleRunes  = 20
)

// DefaultRetryDelays: two retries, after 2 and 4 seconds (D-40).
var DefaultRetryDelays = []time.Duration{2 * time.Second, 4 * time.Second}

// Texts the model and the interface see.
const (
	TextRejected     = "用户拒绝了这次操作"
	TextCancelled    = "已取消"
	TextReadonlyDeny = "当前是只读模式，不能执行改动；请让用户切换审批模式"
)

// Codes only the agent uses (tool results and error events). The rest come
// from internal/tools and internal/agent/provider.
const (
	CodeCancelled = "cancelled"  // the user cancelled the turn
	CodeStepLimit = "step_limit" // a tool call past a step limit was not run
	CodeBusy      = "busy"       // HTTP 409: Send refused a session that has a turn (Submit queues instead); 429: too many turns
	// CodeTruncated: the reply was cut off by the output limit, so its tool calls were not run (D-38).
	CodeTruncated = "truncated"
)

var (
	ErrNoSession = errors.New("no such session")
	ErrBusy      = errors.New("a turn is running")
	ErrTooMany   = errors.New("too many turns running")
	ErrNoTurn    = errors.New("no running turn")
	ErrNoPending = errors.New("no such approval")
	ErrEmpty     = errors.New("empty message")
)

// Model is one chat round; *provider.Client implements it.
type Model interface {
	Chat(ctx context.Context, req provider.Request, onText func(string)) (*provider.Response, error)
}

// Options builds a Runtime.
type Options struct {
	Registry *tools.Registry
	DB       *store.DB
	Config   *ConfigStore
	// NewModel builds the model for a config; nil uses provider.Client.
	NewModel func(Config) Model
}

type Runtime struct {
	reg      *tools.Registry
	db       *store.DB
	cfg      *ConfigStore
	newModel func(Config) Model

	// Step limits of a turn when agent.toml sets none; see DefaultMaxRounds.
	MaxRounds        int
	MaxCallsPerRound int
	MaxCalls         int
	ApprovalTimeout  time.Duration
	// MaxTurns caps turns running at once when agent.toml sets no maxTurns.
	MaxTurns int
	// RetryDelays: waits before each retry of a model request that failed transiently and had
	// not shown any text yet (D-40). Its length is the number of retries.
	RetryDelays []time.Duration
	ctx         context.Context
	stop        context.CancelFunc
	wg          sync.WaitGroup
	mu          sync.Mutex
	turns       map[string]*Turn
	closed      bool
}

func New(o Options) *Runtime {
	ctx, stop := context.WithCancel(context.Background())
	r := &Runtime{
		reg: o.Registry, db: o.DB, cfg: o.Config, newModel: o.NewModel,
		MaxRounds: DefaultMaxRounds, MaxCallsPerRound: DefaultMaxCallsPerRound, MaxCalls: DefaultMaxCalls,
		ApprovalTimeout: DefaultApprovalTimeout, MaxTurns: DefaultMaxTurns,
		RetryDelays: append([]time.Duration(nil), DefaultRetryDelays...),
		ctx:         ctx, stop: stop, turns: map[string]*Turn{},
	}
	if r.newModel == nil {
		r.newModel = func(c Config) Model {
			return &provider.Client{BaseURL: c.BaseURL, APIKey: c.APIKey, Model: c.Model}
		}
	}
	return r
}

// SetModelFactory replaces how models are built (tests, and a future model switcher).
func (r *Runtime) SetModelFactory(f func(Config) Model) {
	r.mu.Lock()
	r.newModel = f
	r.mu.Unlock()
}

func (r *Runtime) Config() *ConfigStore { return r.cfg }

// Close cancels running turns and waits for them to store what they have.
func (r *Runtime) Close() {
	r.mu.Lock()
	r.closed = true
	r.mu.Unlock()
	r.stop()
	r.wg.Wait()
}

func newID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// ---------- sessions ----------

func (r *Runtime) CreateSession(title string) (store.AgentSession, error) {
	return r.db.CreateAgentSession(newID(), strings.TrimSpace(title))
}

func (r *Runtime) Sessions() ([]store.AgentSession, error) { return r.db.AgentSessions() }

// SessionView is GET /api/agent/sessions/{id}.
type SessionView struct {
	store.AgentSession
	Running bool    `json:"running"`
	Pending []Event `json:"pending"`
	// Queued is the user input waiting for the running turn's next step (H1c); absent when none.
	Queued   string      `json:"queued,omitempty"`
	Messages []UIMessage `json:"messages"`
	// Notes are the interface notes (card clicks, undos) in order; cards draw their state from them (H1d).
	Notes []UINote `json:"notes,omitempty"`
	// Usage is the session's token total over the turns the model reported
	// usage for (debugging aid; absent when none did).
	Usage *SessionUsage `json:"usage,omitempty"`
	// ContextWindow is the resolved model window in tokens.
	ContextWindow int `json:"contextWindow"`
	// LastPromptTokens is prompt_tokens from the latest model request that reported usage.
	LastPromptTokens int `json:"lastPromptTokens,omitempty"`
}

// SessionUsage adds up the usage of a session's finished turns.
type SessionUsage struct {
	provider.Usage
	// Turns is how many turns reported usage.
	Turns int `json:"turns"`
}

func sessionUsage(msgs []UIMessage) *SessionUsage {
	var u SessionUsage
	var turnUsage bool
	turns := 0
	for _, m := range msgs {
		switch m.Role {
		case "user":
			if m.Queued {
				continue // sent in the middle of a turn: not a new one
			}
			if turnUsage {
				turns++
			}
			turnUsage = false
		case "assistant":
			if m.Usage != nil {
				u.Add(m.Usage)
				turnUsage = true
			}
		}
	}
	if turnUsage {
		turns++
	}
	if turns == 0 && u.PromptTokens == 0 && u.CompletionTokens == 0 && u.TotalTokens == 0 && !u.CacheReported {
		return nil
	}
	u.Turns = turns
	return &u
}

// SessionExport is GET /api/agent/sessions/{id}/export: the whole conversation as stored,
// UI parts included (they hold what the user saw: cards, usage, attempts). Never a key.
type SessionExport struct {
	Format     string               `json:"format"`
	Version    int                  `json:"version"`
	ExportedAt int64                `json:"exportedAt"`
	Session    store.AgentSession   `json:"session"`
	Messages   []store.AgentMessage `json:"messages"`
}

// Export returns the stored records of a live session.
func (r *Runtime) Export(id string) (*SessionExport, error) {
	sess, err := r.db.AgentSession(id)
	if err != nil {
		return nil, err
	}
	if sess == nil {
		return nil, ErrNoSession
	}
	rows, err := r.db.AgentMessages(id)
	if err != nil {
		return nil, err
	}
	return &SessionExport{Format: "opentone-session", Version: 1, ExportedAt: time.Now().UnixMilli(), Session: *sess, Messages: rows}, nil
}

func (r *Runtime) Session(id string) (*SessionView, error) {
	sess, err := r.db.AgentSession(id)
	if err != nil {
		return nil, err
	}
	if sess == nil {
		return nil, ErrNoSession
	}
	rows, err := r.db.AgentMessages(id)
	if err != nil {
		return nil, err
	}
	t := r.Turn(id)
	msgs := fillOrphansUI(toUI(rows), t != nil)
	cfg := r.cfg.Get()
	lastPrompt, _ := lastPromptFromRows(rows)
	v := &SessionView{
		AgentSession: *sess, Pending: []Event{}, Messages: msgs, Notes: toNotes(rows), Usage: sessionUsage(msgs),
		ContextWindow: ContextWindow(cfg), LastPromptTokens: lastPrompt,
	}
	if t != nil {
		v.Running = true
		v.Pending = t.Pending()
		v.Queued = t.Queued()
	}
	return v, nil
}

// NoteError is a note the sidecar refuses (H1d): Msg says why.
type NoteError struct{ Msg string }

func (e *NoteError) Error() string { return e.Msg }

// Limits of one interface note.
const (
	noteTextRunes = 300
	noteRefMax    = 64
	noteDataBytes = 4096
)

// NoteInput is what the interface tells the conversation (H1d).
type NoteInput struct {
	Kind string
	Text string
	Ref  string
	Data json.RawMessage
}

// Note stores something the user did in the interface (a click on a song card, an undo) as a hidden
// user record, so the model reads it with the history on its next request. It never starts a turn and
// may be written while one runs: records are only appended, and a note that lands in the middle of
// a tool round is moved behind that round's results when the history is built (modelMessages).
func (r *Runtime) Note(sessionID string, in NoteInput) (UINote, error) {
	if in.Kind != NoteCardAction && in.Kind != NoteUndo {
		return UINote{}, &NoteError{"kind 只能是 card_action 或 undo"}
	}
	text := strings.Join(strings.Fields(in.Text), " ")
	if text == "" {
		return UINote{}, &NoteError{"text 不能为空"}
	}
	if utf8.RuneCountInString(text) > noteTextRunes {
		text = string([]rune(text)[:noteTextRunes-1]) + "…"
	}
	ref := strings.TrimSpace(in.Ref)
	if len(ref) > noteRefMax {
		return UINote{}, &NoteError{"ref 太长"}
	}
	var data json.RawMessage
	if d := bytes.TrimSpace(in.Data); len(d) > 0 && string(d) != "null" {
		var obj map[string]any
		if json.Unmarshal(d, &obj) != nil || obj == nil {
			return UINote{}, &NoteError{"data 必须是 JSON 对象"}
		}
		if len(d) > noteDataBytes {
			return UINote{}, &NoteError{"data 太大"}
		}
		data = d
	}
	sess, err := r.db.AgentSession(sessionID)
	if err != nil {
		return UINote{}, err
	}
	if sess == nil {
		return UINote{}, ErrNoSession
	}
	rec := record{
		Message: provider.Message{Role: "user", Content: provider.Str(text)},
		UI:      &recordUI{Hidden: true, Kind: in.Kind, Ref: ref, Data: data},
	}
	raw, err := json.Marshal(rec)
	if err != nil {
		return UINote{}, fmt.Errorf("encode note: %w", err)
	}
	row, err := r.db.AppendAgentMessage(sessionID, rec.Role, raw)
	if err != nil {
		return UINote{}, fmt.Errorf("save note: %w", err)
	}
	return UINote{Seq: row.Seq, Kind: in.Kind, Text: text, Ref: ref, Data: data, CreatedAt: row.CreatedAt}, nil
}

func (r *Runtime) Rename(id, title string) error {
	ok, err := r.db.RenameAgentSession(id, strings.TrimSpace(title))
	if err != nil {
		return err
	}
	if !ok {
		return ErrNoSession
	}
	return nil
}

// Delete cancels a running turn first and waits for it to finish.
func (r *Runtime) Delete(id string) error {
	// Queued input must not start another turn of a session that is going away; a turn that was
	// chained just before is stopped on the next round.
	for i := 0; i < 3; i++ {
		t := r.Turn(id)
		if t == nil {
			break
		}
		t.stopChaining()
		t.cancel()
		select {
		case <-t.Done():
		case <-time.After(10 * time.Second):
		}
	}
	ok, err := r.db.DeleteAgentSession(id)
	if err != nil {
		return err
	}
	if !ok {
		return ErrNoSession
	}
	return nil
}

// Turn returns the running turn of a session, or nil.
func (r *Runtime) Turn(sessionID string) *Turn {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.turns[sessionID]
}

// Cancel stops a running turn. Tools already run are not undone.
func (r *Runtime) Cancel(sessionID string) error {
	t := r.Turn(sessionID)
	if t == nil {
		return ErrNoTurn
	}
	t.cancel()
	return nil
}

// Approve answers a pending approval.
func (r *Runtime) Approve(sessionID, callID string, allow bool) error {
	t := r.Turn(sessionID)
	if t == nil {
		return ErrNoTurn
	}
	if !t.answer(callID, allow) {
		return ErrNoPending
	}
	return nil
}

// ---------- tools ----------

// offered reports whether a tool is given to the model in this mode.
func offered(mode string, t tools.Tool) bool {
	return mode != ApprovalReadonly || t.Risk == tools.RiskRead
}

// NeedsApproval is the approval rule of the in-app agent. downloaded is how
// many songs this turn's earlier downloads already queued: in auto mode a
// download asks once the turn's total would pass BigDownload, so splitting a
// big download into small batches still asks (F3).
func NeedsApproval(mode string, t tools.Tool, args map[string]any, downloaded int) bool {
	switch mode {
	case ApprovalAuto:
		if t.Risk == tools.RiskDestructive {
			return true
		}
		if t.Risk == tools.RiskDownload {
			return downloaded+songCount(args) > BigDownload
		}
		return false
	default: // ask (readonly never gets this far for non-read tools)
		return t.Risk != tools.RiskRead
	}
}

func songCount(args map[string]any) int {
	refs, _ := args["song_refs"].([]any)
	return len(refs)
}

func (r *Runtime) toolDefs() []provider.ToolDef {
	var out []provider.ToolDef
	for _, t := range r.reg.Visible(tools.Caller{Source: tools.SourceApp}) {
		params := map[string]any{}
		for k, v := range t.Schema {
			params[k] = v
		}
		if _, ok := params["properties"]; !ok {
			params["properties"] = map[string]any{} // some vendors insist on it
		}
		out = append(out, provider.ToolDef{Name: t.Name, Description: t.Description, Parameters: params})
	}
	return out
}

// ---------- step limits ----------

// The error's Message is the short reason the interface shows in its quiet
// 「…，后面的 N 次调用没有执行」 line; the Hint tells the model what to do.
const hintWrapUp = "这个调用没有执行。不能再搜索、核对或改动；请调用 show_songs 把要推荐的歌展示出来（只用前面工具返回过的 song_ref），然后直接回答用户并收尾"

func errRoundsUsed(n int) *tools.ToolError {
	return tools.New(CodeStepLimit, fmt.Sprintf("已用满 %d 轮", n), hintWrapUp)
}

func errCallsUsed(n int) *tools.ToolError {
	return tools.New(CodeStepLimit, fmt.Sprintf("已用满 %d 次调用", n), hintWrapUp)
}

func errPerRound(n int) *tools.ToolError {
	return tools.New(CodeStepLimit, fmt.Sprintf("一轮最多 %d 个调用", n), "这个调用没有执行；确实需要的话放到下一轮再调用")
}

// Phases of a turn's tool use.
const (
	phaseTools  = iota // every offered tool
	phaseWrapUp        // the limit is reached: WrapUpTool only, one round
	phaseNone          // no tools: the model answers in text
)

// ---------- turns ----------

// Send starts a turn. The caller reads events from the returned Turn; the turn
// runs to the end even if nobody reads (a closed browser is not a cancel).
// ErrBusy when the session already has a turn (Submit queues instead).
func (r *Runtime) Send(sessionID, text string) (*Turn, error) {
	t, _, err := r.submit(sessionID, text, false)
	return t, err
}

// Submit is Send that does not refuse a session with a running turn: the text is queued as that
// session's one waiting input (more text is added after a newline) and returned merged, with a nil
// Turn. The turn's run loop hands it to the model before its next request; a turn that ends with
// input still queued starts the next turn with it (H1c). Queued input lives in memory only: a
// restart of the sidecar drops it.
func (r *Runtime) Submit(sessionID, text string) (*Turn, string, error) {
	return r.submit(sessionID, text, true)
}

// Withdraw takes back the queued input of a session and returns it ("" when it was already
// handed to the model, or nothing was queued). ErrNoTurn when no turn runs.
func (r *Runtime) Withdraw(sessionID string) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	t := r.turns[sessionID]
	if t == nil {
		return "", ErrNoTurn
	}
	return t.takeQueued(), nil
}

func (r *Runtime) submit(sessionID, text string, queue bool) (*Turn, string, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, "", ErrEmpty
	}
	sess, err := r.db.AgentSession(sessionID)
	if err != nil {
		return nil, "", err
	}
	if sess == nil {
		return nil, "", ErrNoSession
	}
	cfg := r.cfg.Get()
	if !cfg.Configured() {
		return nil, "", provider.ErrNotConfigured()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return nil, "", context.Canceled
	}
	if cur := r.turns[sessionID]; cur != nil {
		if !queue {
			return nil, "", ErrBusy
		}
		merged, ok := cur.enqueue(text)
		if !ok {
			return nil, "", ErrBusy
		}
		return nil, merged, nil
	}
	if max := cfg.TurnLimit(r.MaxTurns); len(r.turns) >= max {
		return nil, "", ErrTooMany
	}
	return r.launchLocked(sessionID, text, cfg), "", nil
}

// launchLocked registers a turn for the session and runs it; r.mu is held. A turn started this
// way replaces the one that just ended, so the session never shows as idle in between.
func (r *Runtime) launchLocked(sessionID, text string, cfg Config) *Turn {
	ctx, cancel := context.WithCancel(r.ctx)
	t := newTurn(sessionID, cancel)
	r.turns[sessionID] = t
	model := r.newModel(cfg)
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		defer close(t.doneCh)
		defer cancel()
		end := r.runSafe(ctx, t, sessionID, text, cfg, model)
		// Leave the running set (or hand it to the next turn) before the terminal event, so a client
		// that sends the next message as soon as it sees done is not refused.
		r.finish(t, sessionID, &end)
		t.emit(end)
	}()
	return t
}

// finish ends a turn's hold on its session. Input the user queued meanwhile starts the session's
// next turn right here, under the same lock a new Send needs, so nothing slips in between; the
// terminal event then says so (Next) and the client follows the new turn. A turn the user stopped
// does not chain: stop means stop, so the waiting input goes back to the client in the terminal
// event (Text, no Next) and is put into the input box again.
func (r *Runtime) finish(t *Turn, sessionID string, end *Event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if end.Reason == ReasonCancelled {
		if text := t.takeQueued(); text != "" {
			end.Text = text
		}
	} else if text := t.takeQueued(); text != "" && !r.closed && r.ctx.Err() == nil {
		if cfg := r.cfg.Get(); cfg.Configured() {
			r.launchLocked(sessionID, text, cfg)
			end.Next, end.Text = true, text
			return
		}
		end.Notice = joinNotice(end.Notice, "待发送的补充没有发出：模型还没有设置")
	}
	delete(r.turns, sessionID)
}

func (r *Runtime) save(sessionID string, rec record) error {
	raw, err := json.Marshal(rec)
	if err != nil {
		return fmt.Errorf("encode message: %w", err)
	}
	if _, err := r.db.AppendAgentMessage(sessionID, rec.Role, raw); err != nil {
		return fmt.Errorf("save message: %w", err)
	}
	return nil
}

func (r *Runtime) history(sessionID string) ([]provider.Message, error) {
	rows, err := r.db.AgentMessages(sessionID)
	if err != nil {
		return nil, err
	}
	return modelMessages(rows), nil
}

func titleOf(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	if utf8.RuneCountInString(text) <= titleRunes {
		return text
	}
	return string([]rune(text)[:titleRunes])
}

func errEvent(err error) Event {
	var me *provider.Error
	if errors.As(err, &me) {
		return Event{Type: EvError, Code: me.Code, Message: me.Message, Hint: me.Hint, Reason: ReasonFailed}
	}
	return Event{Type: EvError, Code: "internal", Message: "对话没有完成", Hint: "请稍后重试", Reason: ReasonFailed}
}

func cancelledEvent() Event {
	return Event{Type: EvError, Code: CodeCancelled, Message: TextCancelled, Reason: ReasonCancelled}
}

// TextTurnPanic is the error event of a turn stopped by a panic (D-32).
const TextTurnPanic = "助手内部出错，已停止本轮"

// runSafe is run with a recover: a panic anywhere in the turn ends that turn
// with an error event instead of taking the sidecar down (D-32). Tool calls
// stored without results are filled in on the next request (fillOrphans).
func (r *Runtime) runSafe(ctx context.Context, t *Turn, sessionID, text string, cfg Config, model Model) (end Event) {
	defer func() {
		if p := recover(); p != nil {
			log.Printf("agent: turn %s panic: %v\n%s", sessionID, p, debug.Stack())
			end = Event{Type: EvError, Code: "internal", Message: TextTurnPanic, Hint: "请重试；反复出现请把日志发给开发者", Reason: ReasonFailed}
		}
	}()
	return r.run(ctx, t, sessionID, text, cfg, model)
}

// run drives one turn and returns its terminal event (done or error).
func (r *Runtime) run(ctx context.Context, t *Turn, sessionID, text string, cfg Config, model Model) Event {
	if err := r.save(sessionID, record{Message: provider.Message{Role: "user", Content: provider.Str(text)}}); err != nil {
		log.Printf("agent: %v", err)
		return errEvent(fmt.Errorf("保存用户消息失败"))
	}
	if err := r.db.SetAgentTitleIfEmpty(sessionID, titleOf(text)); err != nil {
		log.Printf("agent: title: %v", err)
	}
	history, err := r.history(sessionID)
	if err != nil {
		log.Printf("agent: load history: %v", err)
		return errEvent(err)
	}
	var usage provider.Usage
	reported := false
	var turnNotice string
	lim := cfg.Limits(Limits{Rounds: r.MaxRounds, PerRound: r.MaxCallsPerRound, Calls: r.MaxCalls})
	rounds, used := 0, 0
	phase := phaseTools
	var spent *tools.ToolError // why the turn left phaseTools
	system := SystemPrompt()
	defs := r.toolDefs()
	win := ContextWindow(cfg)
	// H1e: every assistant record says which model made it; the turn's first one also what the request
	// was made of (system prompt and tool list by hash, the window), so it can be told apart from a
	// request made with a different prompt or tool list.
	pendingReq := &RequestInfo{PromptHash: shortHash([]byte(system)), ToolsHash: toolsHash(defs), ContextWindow: win}
	stamp := func(ui *recordUI, toolChoice string) *recordUI {
		if ui == nil {
			ui = &recordUI{}
		}
		ui.Service, ui.Model = cfg.Active, cfg.Model
		switch {
		case pendingReq != nil:
			info := *pendingReq
			info.ToolChoice = toolChoice
			ui.Request, pendingReq = &info, nil
		case toolChoice != "":
			ui.Request = &RequestInfo{ToolChoice: toolChoice}
		}
		return ui
	}
	if did, err := r.maybeCompact(ctx, sessionID, cfg, model, system, defs, compactTurnStart); err != nil {
		log.Printf("agent: compact: %v", err)
		turnNotice = "对话压缩未完成：" + err.Error()
	} else if did {
		t.emit(Event{Type: EvCompaction})
	}
	history, err = r.history(sessionID)
	if err != nil {
		log.Printf("agent: load history: %v", err)
		return errEvent(err)
	}
	rows, _ := r.loadRows(sessionID)
	lastPrompt, histAtLast := lastPromptFromRows(rows)
	turnStart := true
	var wrapUpSaved bool
	var contextLimitRetried bool
	for {
		if !turnStart {
			history, err = r.history(sessionID)
			if err != nil {
				log.Printf("agent: load history: %v", err)
				return errEvent(err)
			}
		}
		turnStart = false
		// H1c: what the user sent while the turn ran goes to the model now, as an ordinary user
		// message after everything already in the history (append only, so the cached prefix stays).
		// Not while the turn is wrapping up: that round has its own fixed instructions, and the
		// message waits for the turn to end and start the next one.
		if phase == phaseTools {
			if q := t.takeQueued(); q != "" {
				if err := r.save(sessionID, record{Message: provider.Message{Role: "user", Content: provider.Str(q)}, UI: &recordUI{Queued: true}}); err != nil {
					log.Printf("agent: %v", err)
					return errEvent(fmt.Errorf("保存用户消息失败"))
				}
				history = append(history, provider.Message{Role: "user", Content: provider.Str(q)})
				t.emit(Event{Type: EvUser, Text: q})
			}
		}
		if phase == phaseWrapUp && !wrapUpSaved {
			note := wrapUpUserNote(spent)
			if err := r.save(sessionID, record{Message: provider.Message{Role: "user", Content: provider.Str(note)}, UI: &recordUI{Hidden: true}}); err != nil {
				log.Printf("agent: %v", err)
				return errEvent(fmt.Errorf("保存收尾提示失败"))
			}
			history = append(history, provider.Message{Role: "user", Content: provider.Str(note)})
			wrapUpSaved = true
		}
		if rounds > 0 {
			est := estimateInputTokens(system, defs, history, lastPrompt, histAtLast)
			if est > int(float64(win)*watermarkEmergency) {
				if did, err := r.maybeCompact(ctx, sessionID, cfg, model, system, defs, compactEmergency); err != nil {
					log.Printf("agent: emergency compact: %v", err)
					if turnNotice == "" {
						turnNotice = "紧急压缩未完成：" + err.Error()
					}
				} else if did {
					t.emit(Event{Type: EvCompaction})
				}
				history, err = r.history(sessionID)
				if err != nil {
					return errEvent(err)
				}
				if rows, e := r.loadRows(sessionID); e == nil {
					lastPrompt, histAtLast = lastPromptFromRows(rows)
				}
			}
		}
		histLen := len(history)
		msgs := append([]provider.Message{{Role: "system", Content: provider.Str(system)}}, history...)
		req := provider.Request{Messages: msgs, Tools: defs}
		if phase == phaseNone {
			req.ToolChoice = "none"
		}
		if cfg.SendCacheKey() {
			key := sessionID
			if len(key) > 64 {
				key = key[:64]
			}
			req.PromptCacheKey = key
		}
		var partial strings.Builder
		var res *provider.Response
		var attempts []Attempt
		for {
			partial.Reset()
			res, err = model.Chat(ctx, req, func(d string) {
				partial.WriteString(d)
				t.emit(Event{Type: EvText, Delta: d})
			})
			// D-40: a passing failure is tried again, but only while nothing has been shown:
			// a retry after visible text would repeat it.
			n := len(attempts)
			if err == nil || ctx.Err() != nil || partial.Len() > 0 || n >= len(r.RetryDelays) || !provider.Retryable(err) {
				break
			}
			var me *provider.Error
			errors.As(err, &me)
			delay := r.RetryDelays[n]
			attempts = append(attempts, Attempt{Code: me.Code, DelayMs: delay.Milliseconds()})
			t.emit(retryEvent(me, delay, n+1, len(r.RetryDelays)))
			timer := time.NewTimer(delay)
			select {
			case <-timer.C:
			case <-ctx.Done():
				timer.Stop()
			}
			if ctx.Err() != nil {
				return cancelledEvent()
			}
		}
		if err != nil {
			cancelled := ctx.Err() != nil
			var me *provider.Error
			if !cancelled && errors.As(err, &me) && me.Code == provider.CodeContextLimit && !contextLimitRetried {
				if did, compactErr := r.maybeCompact(ctx, sessionID, cfg, model, system, defs, compactForce); compactErr != nil {
					log.Printf("agent: context-limit compact: %v", compactErr)
					if turnNotice == "" {
						turnNotice = "上下文超限后压缩未完成：" + compactErr.Error()
					}
				} else if did {
					t.emit(Event{Type: EvCompaction})
				}
				history, err = r.history(sessionID)
				if err != nil {
					return errEvent(err)
				}
				if rows, e := r.loadRows(sessionID); e == nil {
					lastPrompt, histAtLast = lastPromptFromRows(rows)
				}
				contextLimitRetried = true
				continue
			}
			if partial.Len() > 0 {
				rec := record{Message: provider.Message{Role: "assistant", Content: provider.Str(partial.String())}, UI: stamp(&recordUI{Cancelled: cancelled, Attempts: attempts}, req.ToolChoice)}
				if !cancelled && errors.As(err, &me) {
					rec.UI.Failed = me
				}
				if saveErr := r.save(sessionID, rec); saveErr != nil {
					log.Printf("agent: %v", saveErr)
				}
			}
			if cancelled {
				return cancelledEvent()
			}
			return errEvent(err)
		}
		if res.Usage != nil {
			usage.Add(res.Usage)
			reported = true
			lastPrompt = res.Usage.PromptTokens
			histAtLast = histLen
		}
		calls := res.ToolCalls
		if phase == phaseNone {
			calls = nil // no tools were offered; ignore a model that calls anyway
		}
		am := provider.Message{Role: "assistant", ToolCalls: calls}
		if res.Content != "" || len(calls) == 0 {
			am.Content = provider.Str(res.Content)
		}
		final := len(calls) == 0
		var turnUsage *provider.Usage
		if final && reported {
			u := usage
			turnUsage = &u
		}
		truncated := res.FinishReason == "length"
		reason := ReasonCompleted
		if final {
			switch {
			case truncated:
				reason = ReasonTruncated
			case spent != nil:
				reason = ReasonLimit
			}
		}
		amRec := record{Message: am}
		if res.Usage != nil {
			u := *res.Usage
			amRec.UI = &recordUI{Usage: &u}
		} else if turnUsage != nil {
			amRec.UI = &recordUI{Usage: turnUsage}
		}
		if len(attempts) > 0 {
			if amRec.UI == nil {
				amRec.UI = &recordUI{}
			}
			amRec.UI.Attempts = attempts
		}
		if reason != ReasonCompleted {
			if amRec.UI == nil {
				amRec.UI = &recordUI{}
			}
			amRec.UI.Reason = reason
		}
		amRec.UI = stamp(amRec.UI, req.ToolChoice)
		if err := r.save(sessionID, amRec); err != nil {
			log.Printf("agent: %v", err)
			return errEvent(fmt.Errorf("保存助手消息失败"))
		}
		history = append(history, am)
		if final {
			if truncated {
				turnNotice = joinNotice(turnNotice, TextTruncatedReply)
			}
			return Event{Type: EvDone, Usage: turnUsage, Notice: turnNotice, Reason: reason}
		}
		if truncated {
			// D-38: the reply hit the output limit, so its calls may be cut off mid-argument.
			// None of them runs; the model is told to send them again, smaller.
			if err := r.failTruncated(t, sessionID, calls, &history); err != nil {
				log.Printf("agent: %v", err)
				return errEvent(err)
			}
			used += len(calls)
		} else if err := r.runToolRound(ctx, t, sessionID, cfg, phase, calls, &history, lim, spent, &used); err != nil {
			log.Printf("agent: %v", err)
			return errEvent(err)
		}
		if ctx.Err() != nil {
			return cancelledEvent()
		}
		switch phase {
		case phaseWrapUp:
			phase = phaseNone
		case phaseTools:
			rounds++
			switch {
			case rounds >= lim.Rounds:
				phase, spent = phaseWrapUp, errRoundsUsed(lim.Rounds)
			case used >= lim.Calls:
				phase, spent = phaseWrapUp, errCallsUsed(lim.Calls)
			}
		}
	}
}

// runtimeKey is the key the runtime gives an idempotent call the model did not key:
// a truncation of session + call fingerprint. Signals only: it is not a secret.
func runtimeKey(sessionID, name string, args map[string]any) string {
	raw, _ := json.Marshal(tools.WithoutIdempotencyKey(args))
	sum := sha256.Sum256(append([]byte(name+"\x00"), raw...))
	return fmt.Sprintf("conv-%s-%x", sessionID, sum[:12])
}

func cancelledRecord(call provider.ToolCall) record {
	rec := toolRecord(call, nil, tools.New(CodeCancelled, "用户取消了这次对话，操作没有执行", ""), "none")
	rec.UI.Cancelled = true
	return rec
}

// TextMaybeDone is the result of a call the window received but never acknowledged before the
// turn was cancelled (D-39): it may well have run.
const TextMaybeDone = "用户取消了这次对话；这个操作已发给 OpenTone 窗口，可能已经执行"

func maybeDoneRecord(call provider.ToolCall, approval string) record {
	rec := toolRecord(call, nil, tools.New(CodeCancelled, TextMaybeDone, "需要时先查询结果，不要直接重做"), approval)
	rec.UI.Cancelled = true
	return rec
}

// TextTruncatedReply is the done notice of a text reply cut off by the output limit (D-38).
const TextTruncatedReply = "回复太长，被截断了"

func errTruncated() *tools.ToolError {
	return tools.New(CodeTruncated, "回复被截断，这次调用的参数可能不完整，没有执行", "请分批、缩短参数后重新调用")
}

func joinNotice(a, b string) string {
	if a == "" {
		return b
	}
	return a + "；" + b
}

// toolRecord builds the tool message: compact JSON (as MCP shows it) for the
// model, the full structure for the interface. A tools.Shown result splits the
// two: show_songs sends the model a one-line receipt and the interface whole songs.
func toolRecord(call provider.ToolCall, result any, terr *tools.ToolError, approval string) record {
	ui := &recordUI{Name: call.Function.Name, Arguments: argsForUI(call.Function.Arguments), Approval: approval}
	var content string
	if terr != nil {
		ui.OK = boolp(false)
		ui.Error = terr
		content = terr.Text()
	} else {
		if result == nil {
			result = map[string]any{}
		}
		ui.OK = boolp(true)
		ui.Result = tools.ForUI(result)
		forModel := tools.ForModel(result)
		if forModel == nil {
			forModel = map[string]any{}
		}
		raw, err := json.Marshal(forModel)
		if err != nil {
			raw = []byte(`{}`)
		}
		content = string(raw)
	}
	return record{Message: provider.Message{Role: "tool", ToolCallID: call.ID, Content: provider.Str(content)}, UI: ui}
}

func (r *Runtime) execCall(ctx context.Context, t *Turn, mode string, call provider.ToolCall) record {
	name := call.Function.Name
	args, ok := parseArgs(call.Function.Arguments)
	if !ok {
		return toolRecord(call, nil, tools.New(tools.CodeInvalidArgs, "参数不是有效的 JSON 对象", "按工具说明重新调用"), "none")
	}
	caller := tools.Caller{Source: tools.SourceApp, SessionID: t.SessionID}
	tool, known := r.reg.LookupFor(caller.Source, name)
	if !known {
		_, terr := r.reg.Invoke(ctx, caller, name, args) // unknown_tool, worded by the registry
		return toolRecord(call, nil, terr, "none")
	}
	// Idempotency in the conversation (D-48). The model is told to carry the same
	// idempotency_key when it repeats a call, so the window can skip a command it
	// already ran. What it sends reaches the window untouched. When it sends none,
	// the runtime supplies one: the session and a fingerprint of the call, so a
	// window command that timed out is not published twice when the model tries it
	// again. A call the model wants to make twice on purpose (play the same songs
	// twice) carries its own key — the prompt says so — and then gets its own.
	if key, terr := tools.IdempotencyKey(args); terr != nil {
		return toolRecord(call, nil, terr, "none")
	} else if key == "" && tool.Idempotent {
		args["idempotency_key"] = runtimeKey(t.SessionID, name, args)
	}
	if !offered(mode, tool) {
		return toolRecord(call, nil, tools.New(tools.CodePermissionOff, TextReadonlyDeny, "如需修改，请让用户在聊天设置里把审批模式改为「每次询问」或「自动」"), "none")
	}
	if d := r.reg.Decide(caller, tool); d.Deny != nil {
		return toolRecord(call, nil, d.Deny, "none")
	}
	if terr := tools.Validate(tool.Schema, args); terr != nil {
		return toolRecord(call, nil, terr, "none")
	}
	approval := "none"
	if NeedsApproval(mode, tool, args, t.downloaded) {
		ev := Event{Type: EvApproval, ID: call.ID, Name: name, Arguments: args, Risk: string(tool.Risk), Summary: tool.Describe(args)}
		ch := t.addPending(ev)
		t.emit(ev)
		timer := time.NewTimer(r.ApprovalTimeout)
		var allow, answered bool
		select {
		case allow = <-ch:
			answered = true
		case <-timer.C:
		case <-ctx.Done():
		}
		timer.Stop()
		t.dropPending(call.ID)
		switch {
		case ctx.Err() != nil:
			return cancelledRecord(call)
		case !answered:
			return toolRecord(call, nil, tools.New(tools.CodeRejected, TextRejected, "5 分钟内没有确认，视为拒绝"), "timeout")
		case !allow:
			return toolRecord(call, nil, tools.New(tools.CodeRejected, TextRejected, ""), "rejected")
		}
		approval = "approved"
		caller.Confirmed = true
	}
	res, terr := r.reg.Invoke(ctx, caller, name, args)
	if terr != nil && ctx.Err() != nil {
		// Failed because the turn was cancelled. A call that succeeded keeps its result even if the
		// cancel came right after: the change happened and the model must not think otherwise.
		if terr.Code == tools.CodeUITimeout {
			// The window got the command and did not answer: it may have run (D-39).
			return maybeDoneRecord(call, approval)
		}
		return cancelledRecord(call)
	}
	if terr == nil && tool.Risk == tools.RiskDownload {
		t.downloaded += songCount(args)
	}
	return toolRecord(call, res, terr, approval)
}

// Test sends a minimal request with cfg and reports a classified error, if any.
func (r *Runtime) Test(ctx context.Context, cfg Config) error {
	cfg = cfg.normalized()
	if !cfg.Configured() {
		return provider.ErrNotConfigured()
	}
	r.mu.Lock()
	f := r.newModel
	r.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	_, err := f(cfg).Chat(ctx, provider.Request{Messages: []provider.Message{
		{Role: "user", Content: provider.Str("只回复两个字母：ok")},
	}}, nil)
	if err != nil && ctx.Err() != nil {
		var me *provider.Error
		if !errors.As(err, &me) {
			return &provider.Error{Code: provider.CodeUnreachable, Message: "连不上模型服务", Hint: "请检查接口地址和网络"}
		}
	}
	return err
}
