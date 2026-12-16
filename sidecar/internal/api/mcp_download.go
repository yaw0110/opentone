package api

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/yaw0110/opentone/sidecar/internal/download"
	"github.com/yaw0110/opentone/sidecar/internal/tools"
	"github.com/yaw0110/opentone/sidecar/internal/util"
)

const (
	mcpDownloadMax     = 100
	mcpDownloadConfirm = 10
	// ponytail: one counter per minute. A refund that lands after the window
	// rolls can under-count; switch to per-enqueue timestamps if that shows up.
	mcpDownloadPerMin = 100

	mappingRequiredText = "需要先在 OpenTone 的『待映射』里确认版本"
	downloadRateText    = "下载太频繁，请稍后再试"
	downloadTooManyText = "一次最多下载 100 首"
)

// mcpDownloadRate counts songs this process actually enqueues for MCP.
// An already-downloaded file and a mapping refusal do not count.
type mcpDownloadRate struct {
	mu     sync.Mutex
	window time.Time
	n      int
}

func (r *mcpDownloadRate) reserve(k int, now time.Time) bool {
	if k <= 0 {
		return true
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.window.IsZero() || now.Sub(r.window) >= time.Minute {
		r.window = now
		r.n = 0
	}
	if r.n+k > mcpDownloadPerMin {
		return false
	}
	r.n += k
	return true
}

func (r *mcpDownloadRate) refund(k int) {
	if k <= 0 {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.n -= k
	if r.n < 0 {
		r.n = 0
	}
}

func (s *Server) downloadTools() []tools.Tool {
	return []tools.Tool{
		{Risk: tools.RiskDownload, OpenWorld: true, Idempotent: true, Name: "download_songs",
			Description: "把歌曲加入 OpenTone 的下载队列。歌曲必须先搜索拿到 song_ref。一次超过 10 首" + windowConfirmation + "。一次最多 100 首。当前平台不能下载、又没有正式映射的歌不会下载。",
			Schema: objSchema([]string{"song_refs"}, map[string]any{
				"song_refs": refsProp("search_songs 等工具返回的 song_ref。必须先搜索，不要编造。"),
			}),
			Call: s.toolDownloadSongs},
		{Risk: tools.RiskDownload, OpenWorld: true, Idempotent: true, Name: "retry_download",
			Description: "重试一个失败或中断的下载。task_id 来自 list_downloads。正在下载、已完成的不能重试。",
			Schema: objSchema([]string{"task_id"}, map[string]any{
				"task_id": strProp("下载任务 id，来自 list_downloads"),
			}),
			Call: s.toolRetryDownload},
	}
}

type mcpDownloadRow struct {
	Ref     string `json:"song_ref"`
	Name    string `json:"name,omitempty"`
	Status  string `json:"status"`
	ID      string `json:"id,omitempty"`
	Message string `json:"message,omitempty"`
}

// Whether the source may download at all is decided by the policy (tools.Decide) before this runs.
func (s *Server) toolDownloadSongs(ctx context.Context, args map[string]any) (any, error) {
	refs, err := argStringList(args, "song_refs")
	if err != nil {
		return nil, err
	}
	if len(refs) == 0 {
		return nil, errArgs("请提供 song_ref")
	}
	if len(refs) > mcpDownloadMax {
		return nil, tools.New(tools.CodeTooMany, downloadTooManyText, "")
	}
	songs, err := s.songsByRefs(refs)
	if err != nil {
		return nil, err
	}
	if c, _ := tools.CallerFrom(ctx); len(songs) > mcpDownloadConfirm && !c.ConfirmedInChat() {
		_, err := s.dispatchToUI(ctx, "download.confirm", map[string]any{"count": len(songs)}, agentOpTimeout("download.confirm"))
		if err != nil {
			return nil, err
		}
	}
	by := s.actorForCtx(tools.CallerFrom(ctx))
	rows := make([]mcpDownloadRow, len(songs))
	type ready struct {
		i    int
		song *util.Song
	}
	var queue []ready
	for i := range songs {
		song := songs[i]
		rows[i] = mcpDownloadRow{Ref: refs[i], Name: song.Name}
		raw, err := json.Marshal(song)
		if err != nil {
			rows[i].Status = "error"
			rows[i].Message = "下载失败"
			continue
		}
		target, err := s.resolveDownloadSong(&song, raw)
		if errors.Is(err, errMappingRequired) {
			rows[i].Status = tools.CodeMappingRequired
			rows[i].Message = mappingRequiredText
			continue
		}
		if err != nil {
			rows[i].Status = "error"
			rows[i].Message = downloadFailText(err)
			continue
		}
		queue = append(queue, ready{i, target})
	}
	if !s.mcpDL.reserve(len(queue), time.Now()) {
		return nil, tools.New(tools.CodeRateLimited, downloadRateText, "")
	}
	refund := 0
	seen := map[string]bool{}
	for _, item := range queue {
		res, err := s.downloads.EnqueueBy(*item.song, by)
		if err != nil {
			refund++
			rows[item.i].Status = "error"
			rows[item.i].Message = downloadFailText(err)
			continue
		}
		rows[item.i].ID = res.ID
		if res.Exists || seen[res.ID] {
			refund++
			if res.Exists {
				rows[item.i].Status = "exists"
			} else {
				rows[item.i].Status = "queued"
			}
			continue
		}
		seen[res.ID] = true
		rows[item.i].Status = "queued"
	}
	s.mcpDL.refund(refund)
	return map[string]any{"results": rows}, nil
}

func mcpRetryAllowed(t download.Task) bool {
	return t.Kind != "export" && t.Status == download.StatusError
}

func (s *Server) toolRetryDownload(_ context.Context, args map[string]any) (any, error) {
	id := argString(args, "task_id")
	if id == "" {
		return nil, errArgs("请提供下载任务 id")
	}
	task, ok := s.downloads.Get(id)
	if !ok {
		return nil, tools.New(tools.CodeNotFound, "没有这个下载任务", "")
	}
	if !mcpRetryAllowed(task) {
		return nil, tools.New(tools.CodeInvalidState, "只能重试失败或中断的下载", "")
	}
	if !s.downloads.Retry(id) {
		return nil, tools.New(tools.CodeNotFound, "没有这个下载任务", "")
	}
	return map[string]any{"id": id}, nil
}
