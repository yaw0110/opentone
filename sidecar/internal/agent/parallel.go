package agent

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/yaw0110/opentone/sidecar/internal/agent/provider"
	"github.com/yaw0110/opentone/sidecar/internal/tools"
)

const maxParallelRead = 4

type callOutcome int

const (
	outcomeCancel callOutcome = iota
	outcomeWrapDeny
	outcomePerRound
	outcomeCallsUsed
	outcomeRun
)

type plannedCall struct {
	call    provider.ToolCall
	outcome callOutcome
}

func planToolCalls(ctx context.Context, calls []provider.ToolCall, phase int, lim Limits, used int, spent *tools.ToolError) ([]plannedCall, int, int) {
	ran := 0
	plans := make([]plannedCall, len(calls))
	for i, call := range calls {
		switch {
		case ctx.Err() != nil:
			plans[i] = plannedCall{call: call, outcome: outcomeCancel}
		case phase == phaseWrapUp && call.Function.Name != WrapUpTool:
			plans[i] = plannedCall{call: call, outcome: outcomeWrapDeny}
		case ran >= lim.PerRound:
			plans[i] = plannedCall{call: call, outcome: outcomePerRound}
		case phase == phaseTools && used >= lim.Calls:
			plans[i] = plannedCall{call: call, outcome: outcomeCallsUsed}
		default:
			ran++
			used++
			plans[i] = plannedCall{call: call, outcome: outcomeRun}
		}
	}
	return plans, ran, used
}

func recordForPlan(p plannedCall, lim Limits, spent *tools.ToolError) record {
	switch p.outcome {
	case outcomeCancel:
		return cancelledRecord(p.call)
	case outcomeWrapDeny:
		return toolRecord(p.call, nil, spent, "none")
	case outcomePerRound:
		return toolRecord(p.call, nil, errPerRound(lim.PerRound), "none")
	case outcomeCallsUsed:
		return toolRecord(p.call, nil, errCallsUsed(lim.Calls), "none")
	default:
		panic("outcomeRun needs execCall")
	}
}

// segmentToolCalls splits calls into execution segments: consecutive read-only
// tools share a segment; each other tool is a segment on its own.
func segmentToolCalls(plans []plannedCall, mode string, reg *tools.Registry) [][]int {
	var segs [][]int
	var read []int
	flush := func() {
		if len(read) > 0 {
			segs = append(segs, read)
			read = nil
		}
	}
	for i, p := range plans {
		tool, known := reg.LookupFor(tools.SourceApp, p.call.Function.Name)
		if known && tool.Risk == tools.RiskRead && offered(mode, tool) {
			read = append(read, i)
			continue
		}
		flush()
		segs = append(segs, []int{i})
	}
	flush()
	return segs
}

func (r *Runtime) runToolRound(ctx context.Context, t *Turn, sessionID string, cfg Config, phase int,
	calls []provider.ToolCall, history *[]provider.Message, lim Limits, spent *tools.ToolError, used *int) error {
	plans, _, newUsed := planToolCalls(ctx, calls, phase, lim, *used, spent)
	*used = newUsed
	segs := segmentToolCalls(plans, cfg.Approval, r.reg)

	for _, idxs := range segs {
		for _, i := range idxs {
			p := plans[i]
			t.emit(Event{Type: EvToolCall, ID: p.call.ID, Name: p.call.Function.Name, Arguments: argsForUI(p.call.Function.Arguments)})
		}
		if len(idxs) > 1 {
			if err := r.finishReadBatch(ctx, t, sessionID, cfg, plans, idxs, lim, spent, history); err != nil {
				return err
			}
			continue
		}
		if err := r.finishOneTool(ctx, t, sessionID, cfg, plans[idxs[0]], lim, spent, history); err != nil {
			return err
		}
	}
	return nil
}

func (r *Runtime) finishOneTool(ctx context.Context, t *Turn, sessionID string, cfg Config, p plannedCall, lim Limits, spent *tools.ToolError, history *[]provider.Message) error {
	started := time.Now()
	var rec record
	switch {
	case p.outcome == outcomeRun && ctx.Err() != nil:
		// Cancelled while an earlier segment ran: never start a call (a write would still happen) after that.
		rec = cancelledRecord(p.call)
	case p.outcome == outcomeRun:
		rec = r.execCall(ctx, t, cfg.Approval, p.call)
	default:
		rec = recordForPlan(p, lim, spent)
	}
	rec.UI.DurationMs = time.Since(started).Milliseconds()
	if err := r.save(sessionID, rec); err != nil {
		return fmt.Errorf("保存工具结果失败: %w", err)
	}
	*history = append(*history, rec.Message)
	t.emit(toolResultEvent(p.call.ID, rec))
	return nil
}

func (r *Runtime) finishReadBatch(ctx context.Context, t *Turn, sessionID string, cfg Config, plans []plannedCall, idxs []int, lim Limits, spent *tools.ToolError, history *[]provider.Message) error {
	recs := make([]record, len(idxs))
	type slot struct {
		pos int
		rec record
	}
	done := make(chan slot, len(idxs))
	var wg sync.WaitGroup
	sem := make(chan struct{}, maxParallelRead)

	for j, i := range idxs {
		p := plans[i]
		if p.outcome != outcomeRun {
			rec := recordForPlan(p, lim, spent)
			recs[j] = rec
			t.emit(toolResultEvent(p.call.ID, rec))
			continue
		}
		wg.Add(1)
		go func(j, i int, call provider.ToolCall) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			started := time.Now()
			var rec record
			if ctx.Err() != nil {
				rec = cancelledRecord(call)
			} else {
				rec = r.execCall(ctx, t, cfg.Approval, call)
			}
			rec.UI.DurationMs = time.Since(started).Milliseconds()
			done <- slot{pos: j, rec: rec}
		}(j, i, p.call)
	}

	go func() {
		wg.Wait()
		close(done)
	}()

	for s := range done {
		recs[s.pos] = s.rec
		t.emit(toolResultEvent(plans[idxs[s.pos]].call.ID, s.rec))
	}

	for j, i := range idxs {
		rec := recs[j]
		if rec.Message.ToolCallID == "" {
			return fmt.Errorf("missing result for tool %s", plans[i].call.ID)
		}
		if err := r.save(sessionID, rec); err != nil {
			return fmt.Errorf("保存工具结果失败: %w", err)
		}
		*history = append(*history, rec.Message)
	}
	return nil
}

// failTruncated answers every call of a reply cut off by the output limit without running any (D-38).
func (r *Runtime) failTruncated(t *Turn, sessionID string, calls []provider.ToolCall, history *[]provider.Message) error {
	for _, c := range calls {
		t.emit(Event{Type: EvToolCall, ID: c.ID, Name: c.Function.Name, Arguments: argsForUI(c.Function.Arguments)})
		rec := toolRecord(c, nil, errTruncated(), "none")
		if err := r.save(sessionID, rec); err != nil {
			return fmt.Errorf("保存工具结果失败: %w", err)
		}
		*history = append(*history, rec.Message)
		t.emit(toolResultEvent(c.ID, rec))
	}
	return nil
}

func toolResultEvent(id string, rec record) Event {
	return Event{Type: EvToolResult, ID: id, OK: rec.UI.OK, Result: rec.UI.Result, Error: rec.UI.Error, DurationMs: rec.UI.DurationMs}
}
