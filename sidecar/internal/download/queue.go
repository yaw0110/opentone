package download

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/yaw0110/opentone/sidecar/internal/config"
	"github.com/yaw0110/opentone/sidecar/internal/provider"
	"github.com/yaw0110/opentone/sidecar/internal/store"
	"github.com/yaw0110/opentone/sidecar/internal/transcode"
	"github.com/yaw0110/opentone/sidecar/internal/util"
)

type Status string

const (
	StatusQueued  Status = "queued"
	StatusRunning Status = "running"
	StatusDone    Status = "done"
	StatusError   Status = "error"
)

type Stage string

const (
	StageQueued      Stage = "queued"
	StageResolving   Stage = "resolving"
	StageDownloading Stage = "downloading"
	StageConverting  Stage = "converting"
	StageVerifying   Stage = "verifying"
	StageDone        Stage = "done"
	StageError       Stage = "error"
)

type Task struct {
	ID         string        `json:"id"`
	Song       util.Song     `json:"song"`
	Status     Status        `json:"status"`
	Stage      Stage         `json:"stage"`
	Progress   float64       `json:"progress"`
	Bytes      int64         `json:"bytes,omitempty"`
	Total      int64         `json:"total,omitempty"`
	Speed      float64       `json:"speed,omitempty"`
	ETA        float64       `json:"eta,omitempty"`
	Format     string        `json:"format,omitempty"`
	Verify     *VerifyResult `json:"verify,omitempty"`
	Path       string        `json:"path,omitempty"`
	Error      string        `json:"error,omitempty"`
	ErrorCode  string        `json:"errorCode,omitempty"`
	Source     string        `json:"source,omitempty"`
	CreatedAt  time.Time     `json:"createdAt"`
	FinishedAt *time.Time    `json:"finishedAt,omitempty"`
	// Final status ("done"/"error") the user has already been notified about.
	Notified      string `json:"notified,omitempty"`
	Kind          string `json:"kind,omitempty"`
	InPath        string `json:"inPath,omitempty"`
	OutPath       string `json:"outPath,omitempty"`
	ExportBitrate int    `json:"-"`
	EmbedTags     bool   `json:"-"`
	WriteLrcFlag  bool   `json:"-"`
	// CreatedBy is who queued it: user, a session id, mcp:<client> or cli (written to the row on insert).
	CreatedBy string `json:"-"`
	gen       int    // bumped by Retry; a run that finishes under an older gen is discarded
}

type downloadDirFn func() string
type configFn func() config.File

type Queue struct {
	mu          sync.Mutex
	tasks       []*Task
	byID        map[string]*Task
	db          *store.DB
	providers   *provider.Registry
	downloadDir downloadDirFn
	cfg         configFn
	jobs        chan string
	cancel      map[string]context.CancelFunc
	active      map[string]chan struct{} // closed when the run of that task has fully ended
	done        chan struct{}            // closed by Close
	seq         atomic.Uint64
	wg          sync.WaitGroup
	hub         *Hub
	lastEmit    map[string]time.Time
	httpClient  *http.Client
	exportSem   chan struct{}
}

func NewQueue(db *store.DB, dataDir string, providers *provider.Registry, downloadDir downloadDirFn, cfg configFn) (*Queue, error) {
	if cfg == nil {
		cfg = func() config.File {
			t := true
			return config.File{DownloadFormat: "mp3", Mp3Bitrate: 320, WriteLrc: &t, EmbedLyrics: &t}
		}
	}
	q := &Queue{
		byID:        make(map[string]*Task),
		db:          db,
		providers:   providers,
		downloadDir: downloadDir,
		cfg:         cfg,
		jobs:        make(chan string, 1024),
		cancel:      make(map[string]context.CancelFunc),
		active:      make(map[string]chan struct{}),
		done:        make(chan struct{}),
		hub:         NewHub(),
		lastEmit:    make(map[string]time.Time),
		httpClient:  provider.StreamClient,
		exportSem:   make(chan struct{}, 2),
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, err
	}
	if err := q.load(); err != nil {
		return nil, err
	}
	for i := 0; i < 3; i++ {
		q.wg.Add(1)
		go q.worker()
	}
	return q, nil
}

// configFile is the config a download run uses.
func (q *Queue) configFile() config.File { return q.cfg() }

func (q *Queue) Hub() *Hub { return q.hub }

// Close cancels running tasks and stops the workers. Unfinished tasks stay queued/running in
// the database and come back as "interrupted" on the next start. Safe to call more than once.
func (q *Queue) Close() {
	q.mu.Lock()
	select {
	case <-q.done:
		q.mu.Unlock()
		return
	default:
	}
	close(q.done)
	for _, cancel := range q.cancel {
		cancel()
	}
	q.mu.Unlock()
	q.wg.Wait()
}

type EnqueueResult struct {
	ID     string `json:"id"`
	Exists bool   `json:"exists,omitempty"`
}

// LocalSource is the 本地音乐 library: its songs are files on this machine already.
const LocalSource = "local"

// ErrNotDownloadable: the song's source has nothing to download (本地音乐).
var ErrNotDownloadable error = notDownloadable{}

type notDownloadable struct{}

func (notDownloadable) Error() string     { return "本地歌曲已经在本机，不用下载" }
func (notDownloadable) ErrorCode() string { return "unsupported" }

func (q *Queue) Enqueue(song util.Song) (*EnqueueResult, error) {
	return q.EnqueueBy(song, store.ActorUser)
}

// EnqueueBy is Enqueue recording who asked for it.
func (q *Queue) EnqueueBy(song util.Song, by string) (*EnqueueResult, error) {
	song.Normalize()
	if song.Source == LocalSource {
		return nil, ErrNotDownloadable
	}
	q.mu.Lock()
	for _, t := range q.tasks {
		if t.Kind == "export" {
			continue
		}
		if t.Song.Source != song.Source || t.Song.ID != song.ID {
			continue
		}
		if t.Status == StatusQueued || t.Status == StatusRunning { // already on its way (D-03)
			id := t.ID
			q.mu.Unlock()
			return &EnqueueResult{ID: id}, nil
		}
		if t.Status == StatusDone && t.Path != "" {
			if _, err := os.Stat(t.Path); err == nil {
				id := t.ID
				q.mu.Unlock()
				return &EnqueueResult{ID: id, Exists: true}, nil
			}
		}
	}

	id := fmt.Sprintf("%d", time.Now().UnixNano()+int64(q.seq.Add(1)))
	t := &Task{
		ID: id, Song: song, Status: StatusQueued, Stage: StageQueued,
		Source: song.Source, CreatedAt: time.Now(), Kind: "download", CreatedBy: by,
	}
	q.tasks = append(q.tasks, t)
	q.byID[id] = t
	snap := *t
	q.mu.Unlock()
	q.changed(snap)
	q.enqueueJob(id)
	return &EnqueueResult{ID: id}, nil
}

func (q *Queue) enqueueJob(id string) {
	select {
	case q.jobs <- id:
	case <-q.done:
	default: // more than 1024 waiting: hand over without blocking the caller
		go func() {
			select {
			case q.jobs <- id:
			case <-q.done:
			}
		}()
	}
}

func (q *Queue) Retry(id string) bool {
	q.mu.Lock()
	t, ok := q.byID[id]
	if !ok {
		q.mu.Unlock()
		return false
	}
	if cancel, ok := q.cancel[id]; ok {
		cancel()
	}
	t.gen++
	t.Status = StatusQueued
	t.Stage = StageQueued
	t.Progress = 0
	t.Bytes, t.Total, t.Speed, t.ETA = 0, 0, 0, 0
	t.Error = ""
	t.ErrorCode = ""
	t.Verify = nil
	t.FinishedAt = nil
	t.Notified = ""
	snap := *t
	q.mu.Unlock()
	q.changed(snap)
	q.enqueueJob(id)
	return true
}

func (q *Queue) List() []Task {
	q.mu.Lock()
	defer q.mu.Unlock()
	out := make([]Task, 0, len(q.tasks))
	for _, t := range q.tasks {
		if t.Kind != "export" {
			out = append(out, *t)
		}
	}
	return out
}

func (q *Queue) ListExports() []Task {
	q.mu.Lock()
	defer q.mu.Unlock()
	out := make([]Task, 0)
	for _, t := range q.tasks {
		if t.Kind == "export" {
			out = append(out, *t)
		}
	}
	return out
}

func (q *Queue) Get(id string) (Task, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	t, ok := q.byID[id]
	if !ok {
		return Task{}, false
	}
	return *t, true
}

// Delete removes the task: its record is soft-deleted (by is who asked); with deleteFile the audio
// and lyrics files on disk are removed for real.
func (q *Queue) Delete(id string, deleteFile bool, by string) bool {
	q.mu.Lock()
	t, ok := q.byID[id]
	if !ok {
		q.mu.Unlock()
		return false
	}
	if cancel, ok := q.cancel[id]; ok {
		cancel()
	}
	path := t.Path
	delete(q.byID, id)
	delete(q.lastEmit, id)
	for i, x := range q.tasks {
		if x.ID == id {
			q.tasks = append(q.tasks[:i], q.tasks[i+1:]...)
			break
		}
	}
	q.mu.Unlock()
	_ = q.db.DeleteDownload(id, by)
	q.hub.Publish("removed", map[string]string{"id": id})
	if deleteFile && path != "" {
		_ = os.Remove(path)
		_ = os.Remove(strings.TrimSuffix(path, filepath.Ext(path)) + ".lrc")
	}
	return true
}

func (q *Queue) worker() {
	defer q.wg.Done()
	for {
		select {
		case id := <-q.jobs:
			q.run(id)
		case <-q.done:
			return
		}
	}
}

func (q *Queue) run(id string) {
	q.mu.Lock()
	// A retried task may still have its previous run winding down (ffmpeg cannot be
	// cancelled); the two must not write the same file at once (D-04).
	for q.active[id] != nil {
		prev := q.active[id]
		q.mu.Unlock()
		<-prev
		q.mu.Lock()
	}
	t, ok := q.byID[id]
	if !ok || t.Status != StatusQueued {
		q.mu.Unlock()
		return
	}
	ended := make(chan struct{})
	q.active[id] = ended
	ctx, cancel := context.WithCancel(context.Background())
	q.cancel[id] = cancel
	gen := t.gen
	t.Status = StatusRunning
	t.Stage = StageResolving
	t.Progress = 0
	t.Error = ""
	t.ErrorCode = ""
	snap := *t
	q.mu.Unlock()
	q.changed(snap)

	var outPath string
	var err error
	if snap.Kind == "export" {
		outPath, err = q.runExport(ctx, id, snap.Song, snap.InPath, snap.Format)
	} else {
		song := snap.Song
		outPath, err = q.downloadWithRetry(ctx, id, &song)
	}

	q.mu.Lock()
	cancelled := ctx.Err() != nil
	cancel()
	delete(q.cancel, id)
	delete(q.active, id)
	close(ended)
	cur, ok := q.byID[id]
	// Deleted, retried meanwhile, or cancelled by Close: this run's outcome no longer counts.
	if !ok || cur.gen != gen || (err != nil && cancelled) {
		q.mu.Unlock()
		return
	}
	now := time.Now()
	if err != nil {
		cur.Status = StatusError
		cur.Stage = StageError
		cur.Error = err.Error()
		cur.ErrorCode = ClassifyError(err)
		cur.Progress = 0
	} else {
		cur.Status = StatusDone
		cur.Stage = StageDone
		cur.Progress = 1
		cur.Path = outPath
		cur.OutPath = outPath
	}
	cur.FinishedAt = &now
	snap = *cur
	q.mu.Unlock()
	q.changed(snap)
}

// downloadWithRetry only retries qualities on the same song/platform. Cross-platform
// rematch is intentionally omitted so we never bypass a source's own access limits.
func (q *Queue) downloadWithRetry(ctx context.Context, id string, song *util.Song) (string, error) {
	path, err := q.downloadOne(ctx, id, song, "")
	if err == nil {
		return path, nil
	}
	firstErr := err
	if ctx.Err() != nil { // cancelled (retry, delete, shutdown): don't start a second attempt
		return "", firstErr
	}
	path, err = q.downloadOne(ctx, id, song, "standard")
	if err == nil {
		return path, nil
	}
	return "", firstErr
}

func (q *Queue) downloadOne(ctx context.Context, id string, song *util.Song, quality string) (string, error) {
	song.Normalize()
	cfg := q.configFile()
	p, ok := q.providers.Get(song.Source)
	if !ok {
		return "", fmt.Errorf("unknown platform %q", song.Source)
	}
	dir := q.downloadDir()
	privateFallback := false
	if err := os.MkdirAll(dir, 0o755); err != nil {
		alt := config.PrivateDownloadDir()
		if alt == "" || alt == dir || !isDenied(err) {
			return "", err
		}
		if err2 := os.MkdirAll(alt, 0o755); err2 != nil {
			return "", err
		}
		dir = alt
		privateFallback = true
	}
	ms := util.ModelSong(song)
	q.setStage(id, StageResolving, 0)

	var rawPath string
	var contentLen int64
	var ext string
	var lrc string
	var srcBitrate int

	var ur *provider.URLResult
	var err error
	if quality != "" {
		ur, err = p.URLWithQuality(ms, quality)
		if err != nil {
			ur, err = p.URL(ms)
		}
	} else {
		ur, err = p.URL(ms)
	}
	if err != nil {
		return "", err
	}
	ext = ur.Ext
	if ext == "" {
		ext = guessExt(ur.URL)
	}
	rawPath = util.BuildDownloadPath(dir, song.Artist, song.Name, ext)
	q.setStage(id, StageDownloading, 0)
	var saved string
	_, contentLen, saved, err = q.fetchToFile(ctx, id, q.clientFor(p), ur.URL, rawPath, provider.FetchHeaders(p, ur))
	if err != nil {
		return "", err
	}
	if saved != rawPath {
		privateFallback = true
		rawPath = saved
	}

	if cfg.WriteLrcEnabled() {
		if text, err := p.Lyrics(ms); err == nil && strings.TrimSpace(text) != "" {
			lrc = text
		}
	}

	finalPath := rawPath
	finalExt := ext
	expectFmt := cfg.Format()
	warnings := []string{}
	if privateFallback {
		warnings = append(warnings, "没有存储权限，已保存到应用私有目录")
	}

	tags := transcode.Tags{Title: song.Name, Artist: song.Artist, Album: song.Album}
	if cfg.EmbedLyricsEnabled() && lrc != "" {
		tags.Lyrics = transcode.StripLRCTimestamps(lrc)
	}
	cover, coverWarn := q.prepareCover(ctx, q.clientForSource(song.Source), song.Cover, dir)
	if cover != "" {
		defer os.Remove(cover)
	}
	if coverWarn != "" {
		warnings = append(warnings, coverWarn)
	}

	tagged := false
	if expectFmt == "mp3" && strings.ToLower(ext) != "mp3" {
		ffmpeg := transcode.FindFFmpeg()
		if ffmpeg == "" {
			if config.PublicMusicDir() != "" {
				warnings = append(warnings, "手机版保存原始格式")
			} else {
				warnings = append(warnings, "未找到 ffmpeg，已保存为原始格式 ."+ext)
			}
			expectFmt = "original"
		} else {
			q.setStage(id, StageConverting, 0)
			probe, _ := transcode.Probe(transcode.FindFFprobe(), rawPath)
			dur := float64(song.Duration)
			if probe != nil {
				srcBitrate = probe.Bitrate
				if dur <= 0 {
					dur = probe.Duration
				}
			}
			br := transcode.EffectiveBitrate(cfg.Bitrate(), srcBitrate)
			mp3Path := util.BuildDownloadPath(dir, song.Artist, song.Name, "mp3")
			err := transcode.Convert(transcode.ConvertOpts{
				FFmpeg: ffmpeg, Src: rawPath, Dst: mp3Path, Format: "mp3", Bitrate: br,
				Tags: tags, Cover: cover, Duration: dur,
				OnProg: func(r float64) { q.setProgress(id, r) },
			})
			if err != nil && cover != "" {
				err = transcode.Convert(transcode.ConvertOpts{
					FFmpeg: ffmpeg, Src: rawPath, Dst: mp3Path, Format: "mp3", Bitrate: br,
					Tags: tags, Duration: dur,
					OnProg: func(r float64) { q.setProgress(id, r) },
				})
				if err == nil {
					warnings = append(warnings, "封面写入失败，已跳过封面")
				}
			}
			if err != nil {
				_ = os.Remove(mp3Path)
				return "", fmt.Errorf("convert: %w", err)
			}
			_ = os.Remove(rawPath)
			finalPath = mp3Path
			finalExt = "mp3"
			contentLen = 0
			tagged = true
		}
	}
	if !tagged {
		if ffmpeg := transcode.FindFFmpeg(); ffmpeg != "" {
			if w, err := transcode.WriteTagsInPlace(ffmpeg, finalPath, tags, cover); err != nil {
				warnings = append(warnings, "写入标签失败: "+err.Error())
			} else {
				// remux changes size; Content-Length no longer applies
				contentLen = 0
				if w != "" {
					warnings = append(warnings, w)
				}
			}
		}
	}

	if cfg.WriteLrcEnabled() && lrc != "" {
		lrcPath := strings.TrimSuffix(finalPath, filepath.Ext(finalPath)) + ".lrc"
		if err := os.WriteFile(lrcPath, []byte(lrc), 0o644); err != nil {
			warnings = append(warnings, "写入歌词失败: "+err.Error())
		}
	}

	q.setStage(id, StageVerifying, 0.99)
	vr := VerifyFile(finalPath, contentLen, float64(song.Duration), expectFmt)
	vr.Warnings = append(warnings, vr.Warnings...)
	q.updateTask(id, func(t *Task) {
		t.Verify = &vr
		t.Format = finalExt
		t.Source = song.Source
		t.Path = finalPath
	})
	if !vr.OK {
		_ = os.Remove(finalPath)
		_ = os.Remove(strings.TrimSuffix(finalPath, filepath.Ext(finalPath)) + ".lrc")
		msg := vr.Message
		if msg == "" {
			msg = "verify failed"
		}
		return "", fmt.Errorf("%s", msg)
	}
	return finalPath, nil
}

// clientFor is the client for p's audio and covers (音源插件 get the guarded one).
func (q *Queue) clientFor(p provider.Provider) *http.Client {
	return provider.FetchClient(p, q.httpClient)
}

// clientForSource is clientFor by platform id; unknown ids get the default client.
func (q *Queue) clientForSource(source string) *http.Client {
	if p, ok := q.providers.Get(source); ok {
		return q.clientFor(p)
	}
	return q.httpClient
}

func (q *Queue) fetchToFile(ctx context.Context, id string, client *http.Client, url, path string, headers map[string]string) (written, contentLen int64, saved string, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, 0, "", err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, 0, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return 0, 0, "", fmt.Errorf("download http %d", resp.StatusCode)
	}
	contentLen = resp.ContentLength
	f, tmp, err := openPart(path, config.DownloadScratchDir())
	if err != nil {
		return 0, 0, "", err
	}
	buf := make([]byte, 32*1024)
	var last time.Time
	var speedEMA float64
	start := time.Now()
	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			if _, err := f.Write(buf[:n]); err != nil {
				_ = f.Close()
				_ = os.Remove(tmp)
				return written, contentLen, "", err
			}
			written += int64(n)
			now := time.Now()
			elapsed := now.Sub(start).Seconds()
			inst := float64(written) / max(elapsed, 0.001)
			if speedEMA == 0 {
				speedEMA = inst
			} else {
				speedEMA = 0.3*inst + 0.7*speedEMA
			}
			var prog float64
			var eta float64
			if contentLen > 0 {
				prog = float64(written) / float64(contentLen)
				remain := float64(contentLen - written)
				if speedEMA > 0 {
					eta = remain / speedEMA
				}
			}
			if now.Sub(last) >= 250*time.Millisecond || written == contentLen {
				last = now
				q.updateTask(id, func(t *Task) {
					t.Stage = StageDownloading
					t.Bytes = written
					t.Total = contentLen
					t.Speed = speedEMA
					t.ETA = eta
					t.Progress = prog
				})
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			_ = f.Close()
			_ = os.Remove(tmp)
			return written, contentLen, "", readErr
		}
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return written, contentLen, "", err
	}
	saved, _, err = commitDownload(tmp, path, config.PrivateDownloadDir())
	if err != nil {
		return written, contentLen, "", err
	}
	q.updateTask(id, func(t *Task) {
		t.Bytes = written
		t.Total = contentLen
		if contentLen > 0 {
			t.Progress = 1
		}
	})
	return written, contentLen, saved, nil
}

func (q *Queue) prepareCover(ctx context.Context, client *http.Client, url, dir string) (path string, warning string) {
	url = strings.TrimSpace(url)
	if url == "" {
		return "", ""
	}
	p, err := q.fetchCover(ctx, client, url, dir)
	if err != nil {
		return "", "封面获取失败，已跳过: " + err.Error()
	}
	return p, ""
}

func (q *Queue) fetchCover(ctx context.Context, client *http.Client, url, dir string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return "", fmt.Errorf("cover http %d", resp.StatusCode)
	}
	// Not the download dir (Music/ rejects .jpg) and not os.TempDir (/data/local/tmp is not writable).
	scratch := config.DownloadScratchDir()
	if err := os.MkdirAll(scratch, 0o755); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(scratch, "opentone-cover-*.jpg")
	if err != nil {
		return "", err
	}
	defer f.Close()
	if _, err := io.Copy(f, resp.Body); err != nil {
		_ = os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

func guessExt(u string) string {
	u = strings.ToLower(strings.Split(u, "?")[0])
	for _, e := range []string{".flac", ".m4a", ".mp3", ".ogg", ".wav", ".aac"} {
		if strings.HasSuffix(u, e) {
			return strings.TrimPrefix(e, ".")
		}
	}
	return "mp3"
}

func (q *Queue) setStage(id string, stage Stage, progress float64) {
	q.updateTask(id, func(t *Task) {
		t.Stage = stage
		if progress > 0 {
			t.Progress = progress
		}
	})
}

func (q *Queue) setProgress(id string, p float64) {
	q.updateTask(id, func(t *Task) {
		t.Progress = p
	})
}

// updateTask applies a progress change and broadcasts it at most 4 times a second per task.
// Progress is not written to the database.
func (q *Queue) updateTask(id string, fn func(*Task)) {
	q.mu.Lock()
	t, ok := q.byID[id]
	// Only a running task takes progress: a run that was retried or cancelled may still be
	// winding down and must not write into the task's fresh state.
	if !ok || t.Status != StatusRunning {
		q.mu.Unlock()
		return
	}
	fn(t)
	if time.Since(q.lastEmit[id]) < 250*time.Millisecond {
		q.mu.Unlock()
		return
	}
	q.lastEmit[id] = time.Now()
	snap := *t
	q.mu.Unlock()
	q.hub.Publish("task", snap)
}

// changed records a status transition: broadcast it and write that one row.
func (q *Queue) changed(t Task) {
	q.hub.Publish("task", t)
	if err := q.save(t); err != nil {
		log.Printf("downloads: save %s: %v", t.ID, err)
	}
	q.mu.Lock()
	if t.Status == StatusDone || t.Status == StatusError {
		delete(q.lastEmit, t.ID)
	} else {
		q.lastEmit[t.ID] = time.Now()
	}
	q.mu.Unlock()
}

// MarkNotified records that the user was told about the task's current final status, so it
// isn't announced again (e.g. on the next launch). False if the task is gone or has moved on.
func (q *Queue) MarkNotified(id string, status Status) bool {
	q.mu.Lock()
	t, ok := q.byID[id]
	if !ok || t.Status != status || (status != StatusDone && status != StatusError) {
		q.mu.Unlock()
		return false
	}
	t.Notified = string(status)
	snap := *t
	q.mu.Unlock()
	_ = q.save(snap)
	return true
}

func (q *Queue) save(tasks ...Task) error {
	rows := make([]store.DownloadRow, 0, len(tasks))
	for _, t := range tasks {
		data, err := json.Marshal(t)
		if err != nil {
			return err
		}
		rows = append(rows, store.DownloadRow{
			ID: t.ID, Kind: t.Kind, Status: string(t.Status), Stage: string(t.Stage), Progress: t.Progress,
			Notified: t.Notified, CreatedAt: t.CreatedAt, FinishedAt: t.FinishedAt, Data: data, CreatedBy: t.CreatedBy,
		})
	}
	return q.db.SaveDownloads(rows)
}

// load restores tasks; whatever was still queued or running when the app last stopped is
// marked as an interrupted error for the user to retry.
func (q *Queue) load() error {
	rows, err := q.db.Downloads()
	if err != nil {
		return err
	}
	var dirty []Task
	for _, r := range rows {
		t := new(Task)
		if err := json.Unmarshal(r.Data, t); err != nil {
			log.Printf("downloads: skipping unreadable row %s: %v", r.ID, err)
			continue
		}
		t.Notified = r.Notified
		if t.Kind == "" {
			t.Kind = "download"
		}
		switch {
		case t.Status == StatusRunning || t.Status == StatusQueued:
			t.Status, t.Stage, t.Error, t.Notified = StatusError, StageError, errInterrupted.Error(), ""
			t.ErrorCode = ClassifyError(errInterrupted)
			dirty = append(dirty, *t)
		case t.Status == StatusError && t.ErrorCode == "":
			// Older rows stored only the raw error. Keep unrecognized text uncoded so a
			// later classifier can still match it.
			if code := ClassifyError(errors.New(t.Error)); code != CodeUnknown {
				t.ErrorCode = code
				dirty = append(dirty, *t)
			}
		}
		q.tasks = append(q.tasks, t)
		q.byID[t.ID] = t
	}
	return q.save(dirty...)
}
