package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"log"

	"github.com/yaw0110/opentone/sidecar/internal/agent/provider"
	"github.com/yaw0110/opentone/sidecar/internal/store"
	"github.com/yaw0110/opentone/sidecar/internal/tools"
)

const wrapUpUserPrefix = "（OpenTone 提示）"

func wrapUpUserNote(spent *tools.ToolError) string {
	return wrapUpUserPrefix + "本次回答的工具调用已到上限（" + spent.Message + "），本轮只能调用 show_songs 把要推荐的歌作为清单展示（只用前面工具返回过的 song_ref），然后直接用文字回答；不能再搜索、核对或改动。请现在收尾。"
}

func (r *Runtime) saveCompaction(sessionID string, p compactionPayload) error {
	raw, err := json.Marshal(p)
	if err != nil {
		return fmt.Errorf("encode compaction: %w", err)
	}
	if _, err := r.db.AppendAgentMessage(sessionID, "compaction", raw); err != nil {
		return fmt.Errorf("save compaction: %w", err)
	}
	return nil
}

func (r *Runtime) loadRows(sessionID string) ([]store.AgentMessage, error) {
	return r.db.AgentMessages(sessionID)
}

func (r *Runtime) maxStoredSeq(rows []store.AgentMessage) int {
	max := 0
	for _, row := range rows {
		if row.Role == "compaction" {
			continue
		}
		if row.Seq > max {
			max = row.Seq
		}
	}
	return max
}

// When maybeCompact runs and what makes it compact.
type compactMode int

const (
	compactTurnStart compactMode = iota // before a turn's first request: above the high watermark
	compactEmergency                    // inside a turn: above the emergency line
	compactForce                        // the model said the prompt is too long: our estimate was low, compact anyway
)

// maybeCompact runs block compaction when the estimate is over the mode's line (always for compactForce);
// the target is the low watermark of the window.
func (r *Runtime) maybeCompact(ctx context.Context, sessionID string, cfg Config, model Model, system string, defs []provider.ToolDef, mode compactMode) (bool, error) {
	rows, err := r.loadRows(sessionID)
	if err != nil {
		return false, err
	}
	win := ContextWindow(cfg)
	highWM := int(float64(win) * watermarkHigh)
	lowWM := int(float64(win) * watermarkLow)
	emWM := int(float64(win) * watermarkEmergency)
	lastPrompt, atLen := lastPromptFromRows(rows)
	msgs := modelMessages(rows)
	est := estimateInputTokens(system, defs, msgs, lastPrompt, atLen)
	limit := highWM
	if mode == compactEmergency {
		limit = emWM
	}
	if mode != compactForce && est <= limit {
		return false, nil
	}
	fixed := estimateInputTokens(system, defs, nil, 0, 0)
	if fixed > lowWM {
		log.Printf("agent: skip compaction: fixed overhead %d tokens above low watermark %d", fixed, lowWM)
		return false, nil
	}
	before := est
	target := lowWM
	if mode == compactForce && est/2 < target {
		// The model refused a prompt we estimated below its limit, so the estimate runs low: halve it.
		target = est / 2
	}
	compressed, level := r.compactToTarget(ctx, cfg, model, system, defs, msgs, win, target, before)
	after := estimateInputTokens(system, defs, compressed, 0, 0)
	p := compactionPayload{
		UpToSeq:      r.maxStoredSeq(rows),
		Messages:     compressed,
		Level:        level,
		TokensBefore: before,
		TokensAfter:  after,
	}
	if err := r.saveCompaction(sessionID, p); err != nil {
		return false, err
	}
	return true, nil
}

func (r *Runtime) compactToTarget(ctx context.Context, cfg Config, model Model, system string, defs []provider.ToolDef, msgs []provider.Message, win, target, before int) ([]provider.Message, int) {
	_ = cfg
	_ = win
	_ = before
	level1 := compactLevel1(msgs)
	if estimateInputTokens(system, defs, level1, 0, 0) <= target {
		return level1, 1
	}
	starts := userRoundStarts(msgs)
	keepFrom := 0
	if len(starts) > keepUserRounds {
		keepFrom = starts[len(starts)-keepUserRounds]
	}
	out := level1
	level := 1
	if keepFrom > 0 {
		summaryText, err := r.modelSummarize(ctx, model, msgs, 0, keepFrom)
		if err == nil && summaryText != "" {
			prefix := provider.Message{Role: "user", Content: provider.Str(compactionSummaryPrefix + summaryText)}
			rest := append([]provider.Message(nil), level1[keepFrom:]...)
			out = append([]provider.Message{prefix}, rest...)
			level = 2
		}
	}
	return dropUntilTarget(system, defs, out, target), level
}

func (r *Runtime) modelSummarize(ctx context.Context, model Model, msgs []provider.Message, from, to int) (string, error) {
	body := roundTextForSummary(msgs, from, to)
	if body == "" {
		return "", nil
	}
	req := provider.Request{Messages: []provider.Message{
		{Role: "system", Content: provider.Str(summarySystem)},
		{Role: "user", Content: provider.Str(body)},
	}}
	res, err := model.Chat(ctx, req, nil)
	if err != nil {
		return "", err
	}
	return res.Content, nil
}
