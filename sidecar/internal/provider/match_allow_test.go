package provider

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/yaw0110/opentone/sidecar/internal/model"
)

func TestMatchAllowListSkipsOtherPlatforms(t *testing.T) {
	var kuwo, kugou atomic.Int32
	hit := func(id string, n *atomic.Int32) *Fake {
		return &Fake{
			IDVal: id, NameVal: id,
			SearchFn: func(string, int, int) ([]model.Song, bool, error) {
				n.Add(1)
				return []model.Song{{ID: id + "1", Name: "\u6674\u5929", Artist: "\u5468\u6770\u4f26", Source: id, Duration: 200}}, false, nil
			},
		}
	}
	reg := NewRegistry(hit("kuwo", &kuwo), hit("kugou", &kugou))
	song := model.Song{ID: "q", Name: "\u6674\u5929", Artist: "\u5468\u6770\u4f26", Source: "qq", Duration: 200}
	got := Match(context.Background(), reg, song, nil, []string{"kuwo"})
	if kugou.Load() != 0 {
		t.Fatalf("disabled platform searched: %d", kugou.Load())
	}
	if kuwo.Load() == 0 {
		t.Fatal("allowed platform not searched")
	}
	if len(got) != 1 || got[0].Song.Source != "kuwo" {
		t.Fatalf("got %+v", got)
	}

	kuwo.Store(0)
	got = Match(context.Background(), reg, song, nil, []string{})
	if kuwo.Load() != 0 || len(got) != 0 {
		t.Fatalf("empty allow should search nothing: calls %d got %d", kuwo.Load(), len(got))
	}
}
