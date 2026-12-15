package api

import (
	"testing"

	"github.com/yaw0110/opentone/sidecar/internal/rules"
	"github.com/yaw0110/opentone/sidecar/internal/util"

	"github.com/yaw0110/opentone/sidecar/internal/model"
)

func cand(id, source string, score int, playable bool) matchCand {
	return matchCand{
		Song:  util.Song{Song: model.Song{ID: id, Name: id, Source: source}, Playable: playable},
		Score: score,
	}
}

// Same inputs as app/src/stores/sourceMap.test.ts "prefers higher-priority platforms, then score".
func TestOrderCandidatesMatchesFrontend(t *testing.T) {
	cands := []matchCand{
		cand("1", "kugou", 90, true),
		cand("2", "kuwo", 80, true),
		cand("3", "netease", 95, true),
		cand("4", "kuwo", 85, true),
	}
	got := prepareCandidates(cands, rules.Engine{}, []string{"kuwo", "netease", "kugou"}, "")
	var ids []string
	for _, c := range got {
		ids = append(ids, c.Song.ID)
	}
	want := []string{"4", "2", "3", "1"}
	if len(ids) != len(want) {
		t.Fatalf("ids %v", ids)
	}
	for i := range want {
		if ids[i] != want[i] {
			t.Fatalf("ids %v, want %v", ids, want)
		}
	}
}

func TestPrepareCandidatesDropsUnplayableAndBlocked(t *testing.T) {
	cands := []matchCand{
		cand("locked", "kuwo", 190, false),
		cand("nope", "kugou", 180, true),
		cand("ok", "netease", 160, true),
	}
	eng := rules.New([]rules.Rule{rules.SongRule("kugou", "nope", "nope")})
	got := prepareCandidates(cands, eng, []string{"kuwo", "kugou", "netease"}, "晴天")
	if len(got) != 1 || got[0].Song.ID != "ok" {
		t.Fatalf("got %+v", got)
	}
}
