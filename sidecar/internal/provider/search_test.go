package provider

import (
	"testing"

	"github.com/yaw0110/opentone/sidecar/internal/util"

	"github.com/yaw0110/opentone/sidecar/internal/model"
)

func TestScoreMatchLivePenalty(t *testing.T) {
	q := model.Song{Name: "晴天", Artist: "周杰伦", Duration: 269}
	orig := model.Song{Name: "晴天", Artist: "周杰伦", Duration: 269, Extra: map[string]string{"playable": "true"}}
	live := model.Song{Name: "晴天 (Live)", Artist: "周杰伦", Duration: 270, Extra: map[string]string{"playable": "true"}}
	dj := model.Song{Name: "晴天 (DJ版)", Artist: "周杰伦", Duration: 200, Extra: map[string]string{"playable": "true"}}
	unplay := model.Song{Name: "晴天", Artist: "周杰伦", Duration: 269, Extra: map[string]string{"playable": "false"}}

	so := ScoreMatch(q, orig)
	sl := ScoreMatch(q, live)
	sd := ScoreMatch(q, dj)
	if so <= sl || so <= sd {
		t.Fatalf("original should beat live/dj: orig=%d live=%d dj=%d", so, sl, sd)
	}
	if ScoreMatch(q, unplay) >= 0 {
		t.Fatal("unplayable must be rejected")
	}
	near := model.Song{Name: "晴天", Artist: "周杰伦", Duration: 272, Extra: map[string]string{"playable": "true"}}
	far := model.Song{Name: "晴天", Artist: "周杰伦", Duration: 320, Extra: map[string]string{"playable": "true"}}
	if ScoreMatch(q, near) <= ScoreMatch(q, far) {
		t.Fatalf("duration within 5s should score higher")
	}
}

// D-17: 环绕 / 8D / 教学 / 钢琴 / 加速 / 降调 / 合集 stay selectable, but must not clear the auto-substitute bar.
func TestScoreMatchNonOriginalStaysUnderAutoBar(t *testing.T) {
	q := model.Song{Name: "十年", Artist: "陈奕迅", Duration: 205}
	playable := map[string]string{"playable": "true"}
	for _, name := range []string{
		"十年 (3D环绕版)",
		"十年 (8D)",
		"十年 (教学)",
		"十年 (钢琴版)",
		"十年 (加速版)",
		"十年 (降调版)",
		"十年 (合集)",
	} {
		sc := ScoreMatch(q, model.Song{Name: name, Artist: "陈奕迅", Duration: 205, Extra: playable})
		if sc < 0 || sc >= 150 {
			t.Errorf("%q score=%d, want a manual candidate under 150", name, sc)
		}
	}
	// Artist overlap is +10 each, so a flat -50 still clears 150. The ceiling has to hold.
	crew := "陈奕迅、A、B、C、D、E、F、G、H"
	sc := ScoreMatch(
		model.Song{Name: "十年", Artist: crew, Duration: 205},
		model.Song{Name: "十年 (3D环绕版)", Artist: crew, Duration: 205, Extra: playable},
	)
	if sc < 0 || sc >= 150 {
		t.Fatalf("many-artist 环绕 score=%d, want under 150", sc)
	}
}

func TestExtFromMediaURL(t *testing.T) {
	for in, want := range map[string]string{
		"https://upos.bilivideo.com/x/44053694401-1-30280.m4s?deadline=1": "m4a",
		"https://example.com/a.MP3?x=1":                                   "mp3",
	} {
		if got := util.ExtFromURL(in); got != want {
			t.Fatalf("ExtFromURL(%q)=%q want %q", in, got, want)
		}
	}
}

// Accompaniments and excerpts are not the song: never offered as a substitute for it.
func TestScoreMatchRejectsAccompanimentAndExcerpts(t *testing.T) {
	q := model.Song{Name: "晴天", Artist: "周杰伦", Duration: 269}
	for _, name := range []string{"晴天 (伴奏)", "晴天（纯音乐）", "晴天 Instrumental", "晴天 KTV版", "晴天 (30秒Live片段)", "晴天 试听版", "晴天 Off Vocal"} {
		if sc := ScoreMatch(q, model.Song{Name: name, Artist: "周杰伦", Duration: 269}); sc >= 0 {
			t.Errorf("%q scored %d, want rejected", name, sc)
		}
	}
	// Live / DJ / remix versions stay as (penalised) candidates.
	if sc := ScoreMatch(q, model.Song{Name: "晴天 (Live)", Artist: "周杰伦", Duration: 269}); sc < 0 {
		t.Errorf("live version rejected: %d", sc)
	}
	// Asking for an accompaniment may still find one.
	qa := model.Song{Name: "晴天 (伴奏)", Artist: "周杰伦", Duration: 269}
	if sc := ScoreMatch(qa, model.Song{Name: "晴天 伴奏", Artist: "周杰伦", Duration: 269}); sc < 0 {
		t.Errorf("accompaniment for accompaniment rejected: %d", sc)
	}
}
