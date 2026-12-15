package download

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/yaw0110/opentone/sidecar/internal/provider"
	"github.com/yaw0110/opentone/sidecar/internal/store"
	"github.com/yaw0110/opentone/sidecar/internal/transcode"
	"github.com/yaw0110/opentone/sidecar/internal/util"

	"github.com/yaw0110/opentone/sidecar/internal/model"
)

type timeoutNetError struct{ msg string }

func (e timeoutNetError) Error() string { return e.msg }
func (timeoutNetError) Timeout() bool   { return true }
func (timeoutNetError) Temporary() bool { return true }

func TestClassifyError(t *testing.T) {
	exitErr := exec.Command("false").Run()
	if exitErr == nil {
		t.Fatal("false exited 0")
	}
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"qq vip", errors.New("no valid download url found or vip required"), CodeVIPRequired},
		{"netease vip", errors.New("download url not found (might be vip or copyright restricted)"), CodeVIPRequired},
		{"kugou paid", errors.New("download url not found (might be paid song)"), CodeVIPRequired},
		{"fivesing url", errors.New("no valid download url found"), CodeVIPRequired},
		{"kugou cookie", errors.New("cookie required for kugou vip download"), CodeVIPRequired},
		{"public url", errors.New("public download url not found"), CodeVIPRequired},
		{"kugou v2", errors.New("kugou songinfo v2 download url not found"), CodeVIPRequired},
		{"quality account", errors.New("qq audio quality flac is unavailable for this song or account"), CodeVIPRequired},
		{"migu quality", errors.New("migu returned no accessible download quality"), CodeVIPRequired},

		{"netease missing", errors.New("netease song not found"), CodeNotFound},
		{"qq detail", errors.New("song detail not found"), CodeNotFound},
		{"qianqian info", errors.New("song info not found"), CodeNotFound},
		{"qq song id", errors.New("qq song id not found"), CodeNotFound},
		{"jamendo", errors.New("track not found"), CodeNotFound},
		{"spotify", errors.New("spotify track 3X was not found"), CodeNotFound},
		{"http 404", errors.New("download http 404"), CodeNotFound},

		{"deadline", context.DeadlineExceeded, CodeNetwork},
		{"refused", &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}, CodeNetwork},
		{"url dial", &url.Error{Op: "Get", URL: "http://music.example/a", Err: &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}}, CodeNetwork},
		{"unexpected eof", fmt.Errorf("read: %w", io.ErrUnexpectedEOF), CodeNetwork},
		{"download 500", errors.New("download http 500"), CodeNetwork},
		{"download 502", errors.New("download http 502"), CodeNetwork},
		{"request 503", errors.New("http request failed: status 503"), CodeNetwork},
		{"migu 500", errors.New("migu listen endpoint returned status 500"), CodeNetwork},
		{"io timeout", errors.New("dial tcp 1.2.3.4:80: i/o timeout"), CodeNetwork},
		{"connect refused text", errors.New("dial tcp 127.0.0.1:1: connect: connection refused"), CodeNetwork},
		{"deadline text", errors.New("context deadline exceeded"), CodeNetwork},

		{"http 403", errors.New("download http 403"), CodeRateLimited},
		{"http 412", errors.New("download http 412"), CodeRateLimited},
		{"http 429", errors.New("download http 429"), CodeRateLimited},
		{"request 429", errors.New("http request failed: status 429"), CodeRateLimited},
		{"soda 403", errors.New("download status: 403"), CodeRateLimited},

		{"ffmpeg missing", errors.New("ffmpeg not found; install with: brew install ffmpeg"), CodeFFmpegMissing},
		{"ffmpeg missing short", errors.New("ffmpeg not found"), CodeFFmpegMissing},
		{"convert missing ffmpeg", errors.New("convert: ffmpeg not found; install with: brew install ffmpeg"), CodeFFmpegMissing},
		{"exec not found", fmt.Errorf("permission denied: %w", exec.ErrNotFound), CodeFFmpegMissing},
		{"fork missing ffmpeg", errors.New("fork/exec /opt/homebrew/bin/ffmpeg: no such file or directory"), CodeFFmpegMissing},

		{"convert text", errors.New("convert: ffmpeg: exit status 1: Invalid data found when processing input"), CodeTranscode},
		{"ffmpeg exit", fmt.Errorf("ffmpeg: %w: Invalid data found when processing input", exitErr), CodeTranscode},

		{"no space", &os.PathError{Op: "write", Path: "/tmp/a.mp3", Err: syscall.ENOSPC}, CodeDisk},
		{"permission", &os.PathError{Op: "mkdir", Path: "/Music", Err: os.ErrPermission}, CodeDisk},
		{"not a directory", errors.New("mkdir /Music/not-a-dir: not a directory"), CodeDisk},
		{"permission text", errors.New("open /Music/a.mp3: permission denied"), CodeDisk},
		{"no space text", errors.New("write /Music/a.mp3: no space left on device"), CodeDisk},

		{"interrupted sentinel", errInterrupted, CodeInterrupted},
		{"interrupted text", errors.New("interrupted"), CodeInterrupted},
		{"interrupted wrapped", fmt.Errorf("stop: %w", errInterrupted), CodeInterrupted},

		{"verify", errors.New("verify failed"), CodeUnknown},
		{"unknown platform", errors.New(`unknown platform "qq"`), CodeUnknown},
		{"quality unavailable", errors.New("bilibili audio quality hi-res is unavailable"), CodeUnknown},
		{"lyric missing", errors.New("lyric is empty or not found"), CodeUnknown},
		{"album missing", errors.New("album not found"), CodeUnknown},
		{"http 401", errors.New("download http 401"), CodeUnknown},
		{"nil", nil, CodeUnknown},

		{"timeout beats vip text", timeoutNetError{msg: "no valid download url found or vip required"}, CodeNetwork},
		{"deadline beats vip text", fmt.Errorf("no valid download url found or vip required: %w", context.DeadlineExceeded), CodeNetwork},
		{"disk beats vip text", fmt.Errorf("no valid download url found or vip required: %w", &os.PathError{Op: "write", Path: "a.mp3", Err: syscall.ENOSPC}), CodeDisk},
		{"exit beats vip text", fmt.Errorf("no valid download url found or vip required: %w", exitErr), CodeTranscode},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ClassifyError(tc.err); got != tc.want {
				msg := ""
				if tc.err != nil {
					msg = tc.err.Error()
				}
				t.Fatalf("ClassifyError(%q) = %s, want %s", msg, got, tc.want)
			}
		})
	}
}

func TestTaskFailureCarriesErrorCode(t *testing.T) {
	t.Run("vip url", func(t *testing.T) {
		q := newTestQueue(t, &provider.Fake{
			IDVal: "qq", NameVal: "QQ",
			URLFn: func(*model.Song) (*provider.URLResult, error) {
				return nil, errors.New("no valid download url found or vip required")
			},
		}, nil)
		got := enqueueFail(t, q, "江南")
		if got.Error != "no valid download url found or vip required" || got.ErrorCode != CodeVIPRequired {
			t.Fatalf("error %q code %q", got.Error, got.ErrorCode)
		}
	})

	t.Run("http 429", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "slow down", http.StatusTooManyRequests)
		}))
		t.Cleanup(srv.Close)
		q := newTestQueue(t, &provider.Fake{
			IDVal: "qq", NameVal: "QQ",
			URLFn: func(*model.Song) (*provider.URLResult, error) {
				return &provider.URLResult{URL: srv.URL, Ext: "mp3"}, nil
			},
		}, nil)
		got := enqueueFail(t, q, "江南")
		if got.Error != "download http 429" || got.ErrorCode != CodeRateLimited {
			t.Fatalf("error %q code %q", got.Error, got.ErrorCode)
		}
	})

	t.Run("download dir is a file", func(t *testing.T) {
		dir := t.TempDir()
		blocker := filepath.Join(dir, "blocker")
		if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		q := newTestQueue(t, &provider.Fake{IDVal: "qq", NameVal: "QQ"}, func() string { return blocker })
		got := enqueueFail(t, q, "江南")
		if got.ErrorCode != CodeDisk || got.Error == "" {
			t.Fatalf("error %q code %q", got.Error, got.ErrorCode)
		}
	})

	t.Run("export", func(t *testing.T) {
		dir := t.TempDir()
		in := filepath.Join(dir, "in.mp3")
		if err := os.WriteFile(in, []byte("not audio"), 0o644); err != nil {
			t.Fatal(err)
		}
		q := newTestQueue(t, &provider.Fake{IDVal: "qq", NameVal: "QQ"}, func() string { return dir })
		id := "e-bad"
		q.mu.Lock()
		et := &Task{
			ID: id, Status: StatusQueued, Stage: StageQueued, Kind: "export",
			Format: "mp3", InPath: in, OutPath: filepath.Join(dir, "out.mp3"),
			CreatedAt: time.Now(),
			Song:      util.Song{Song: model.Song{ID: "1", Name: "江南", Source: "qq"}},
		}
		q.tasks = append(q.tasks, et)
		q.byID[id] = et
		q.mu.Unlock()
		q.enqueueJob(id)
		got := waitStatus(t, q, id, StatusError)
		want := CodeTranscode
		if transcode.FindFFmpeg() == "" {
			want = CodeFFmpegMissing
		}
		if got.ErrorCode != want || got.Error == "" {
			t.Fatalf("export error %q code %q, want %s", got.Error, got.ErrorCode, want)
		}
	})
}

func TestReloadClassifiesStoredError(t *testing.T) {
	dir := t.TempDir()
	db := testDB(t, dir)
	row := func(id, status, errText string) store.DownloadRow {
		task := Task{
			ID: id, Status: Status(status), Stage: Stage(status), Kind: "download",
			Error: errText, CreatedAt: time.Now(),
			Song: util.Song{Song: model.Song{ID: id, Name: "江南", Source: "qq"}},
		}
		data, _ := json.Marshal(task)
		return store.DownloadRow{ID: id, Kind: "download", Status: status, Stage: status, CreatedAt: task.CreatedAt, Data: data}
	}
	if err := db.SaveDownloads([]store.DownloadRow{
		row("vip", "error", "no valid download url found or vip required"),
		row("odd", "error", "verify failed"),
		row("ok", "done", ""),
	}); err != nil {
		t.Fatal(err)
	}
	open := func() *Queue {
		q, err := NewQueue(db, dir, provider.NewRegistry(), func() string { return dir }, testCfg)
		if err != nil {
			t.Fatal(err)
		}
		return q
	}
	q := open()
	if got, _ := q.Get("vip"); got.Error != "no valid download url found or vip required" || got.ErrorCode != CodeVIPRequired {
		t.Fatalf("stored vip: %+v", got)
	}
	if got, _ := q.Get("odd"); got.Error != "verify failed" || got.ErrorCode != "" {
		t.Fatalf("unrecognized error should keep its text and no code: %+v", got)
	}
	if got, _ := q.Get("ok"); got.Status != StatusDone || got.ErrorCode != "" {
		t.Fatalf("done task: %+v", got)
	}
	q.Close()

	q = open()
	if got, _ := q.Get("vip"); got.ErrorCode != CodeVIPRequired || got.Error != "no valid download url found or vip required" {
		t.Fatalf("code should persist: %+v", got)
	}
	q.Close()
}

func newTestQueue(t *testing.T, fake *provider.Fake, dirFn func() string) *Queue {
	t.Helper()
	dir := t.TempDir()
	if dirFn == nil {
		music := filepath.Join(dir, "Music")
		dirFn = func() string { return music }
	}
	q, err := NewQueue(testDB(t, dir), dir, provider.NewRegistry(fake), dirFn, testCfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { q.Close() })
	return q
}

func enqueueFail(t *testing.T, q *Queue, name string) Task {
	t.Helper()
	song := util.Song{Song: model.Song{ID: name, Name: name, Artist: "B", Source: "qq", Duration: 30}}
	song.Normalize()
	res, err := q.Enqueue(song)
	if err != nil {
		t.Fatal(err)
	}
	return waitStatus(t, q, res.ID, StatusError)
}
