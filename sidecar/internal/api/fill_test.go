package api

import (
	"context"
	"encoding/json"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/yaw0110/opentone/sidecar/internal/provider"

	"github.com/yaw0110/opentone/sidecar/internal/model"
)

func TestBackgroundFillDoesNotTakeForegroundSlot(t *testing.T) {
	release := make(chan struct{})
	var once sync.Once
	free := func() { once.Do(func() { close(release) }) }
	entered := make(chan struct{}, 1)
	kuwo := &provider.Fake{
		IDVal: "kuwo", NameVal: "\u9177\u6211",
		SearchFn: func(string, int, int) ([]model.Song, bool, error) {
			select {
			case entered <- struct{}{}:
			default:
			}
			<-release
			return nil, false, nil
		},
	}
	qq := &provider.Fake{
		IDVal: "qq", NameVal: "QQ",
		SearchFn: func(string, int, int) ([]model.Song, bool, error) {
			return nil, false, nil
		},
	}
	dir := t.TempDir()
	srv, err := New(Options{
		Token:    "t",
		Config:   filepath.Join(dir, "config.toml"),
		DataDir:  filepath.Join(dir, "data"),
		Registry: provider.NewRegistry(qq, kuwo),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		free()
		_ = srv.Shutdown(context.Background())
	})

	raw := json.RawMessage(`{"id":"1","source":"qq","name":"\u6674\u5929","artist":"\u5468\u6770\u4f26"}`)
	if _, err := srv.db.UpsertSourceMapPending([]json.RawMessage{raw}); err != nil {
		t.Fatal(err)
	}
	// Cap 1: if the background match took this semaphore, the send below would block.
	srv.matchSem = make(chan struct{}, 1)
	srv.pokeFill()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("background did not start matching")
	}
	select {
	case srv.matchSem <- struct{}{}:
		<-srv.matchSem
	case <-time.After(200 * time.Millisecond):
		t.Fatal("foreground slot not available while background is matching")
	}
	select {
	case srv.bgSem <- struct{}{}:
		t.Fatal("background semaphore should be held")
	default:
	}
	free()
}
