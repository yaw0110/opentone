package provider

import (
	"context"
	"testing"
	"time"

	"github.com/yaw0110/opentone/sidecar/internal/model"
)

func TestLyricsQueryBilibili(t *testing.T) {
	for name, want := range map[string]string{
		"【周杰伦】50首精选合集/后台播放/无损音质 - 001.周杰伦-晴天":                    "周杰伦 晴天",
		"【无损音质】【R&amp;B】永不失联的爱 - VN20260119_154128":              "永不失联的爱",
		"在百万豪装录音棚大声听 单依纯《永不失联的爱》【Hi-res】":                        "永不失联的爱",
		"永不失联的爱 (R&amp;B Ver.)｜微醺buff Cover｜原唱 周兴哲":              "永不失联的爱 (R&B Ver.)",
		"【越南语中字】TÌNH YÊU KHÔNG THỀ PHÁ Vỡ - lv_0_20231204105530": "TÌNH YÊU KHÔNG THỀ PHÁ Vỡ",
		"单依纯 - 永不失联的爱 (Dj小亿)  #dj抖音版":                            "永不失联的爱 (Dj小亿)",
	} {
		if got, _ := LyricsQuery(model.Song{Source: "bilibili", Name: name}); got != want {
			t.Errorf("LyricsQuery(%q) = %q, want %q", name, got, want)
		}
	}
	if got, _ := LyricsQuery(model.Song{Source: "migu", Name: "晴天", Artist: "周杰伦/x"}); got != "晴天 周杰伦" {
		t.Errorf("non-bilibili keyword = %q", got)
	}
}

// D-02: these titles used to index an empty slice and panic.
func TestLyricsQueryBilibiliEmptyTitle(t *testing.T) {
	for _, name := range []string{"", "|", "｜｜", " - "} {
		if got, _ := LyricsQuery(model.Song{Source: "bilibili", Name: name}); got != "" {
			t.Errorf("LyricsQuery(%q) = %q, want empty keyword", name, got)
		}
	}
}

func TestFallbackLyricsPicksBestSyncedMatch(t *testing.T) {
	var searched string
	netease := &Fake{
		IDVal: "netease",
		SearchFn: func(kw string, _, _ int) ([]model.Song, bool, error) {
			searched = kw
			return []model.Song{
				{ID: "live", Name: "晴天 (Live)", Artist: "周杰伦", Duration: 270, Source: "netease"},
				{ID: "cover", Name: "晴天", Artist: "某翻唱", Duration: 268, Source: "netease"},
				{ID: "orig", Name: "晴天", Artist: "周杰伦", Duration: 269, Source: "netease"},
			}, false, nil
		},
		LyricsFn: func(s *model.Song) (string, error) { return "[00:01.00]" + s.ID, nil },
	}
	kuwo := &Fake{
		IDVal: "kuwo",
		SearchFn: func(string, int, int) ([]model.Song, bool, error) {
			return []model.Song{{ID: "plain", Name: "晴天", Artist: "周杰伦", Duration: 269, Source: "kuwo"}}, false, nil
		},
		LyricsFn: func(*model.Song) (string, error) { return "plain text only", nil },
	}
	bili := model.Song{Source: "bilibili", Name: "【周杰伦】精选 - 001.周杰伦-晴天", Duration: 270}

	lrc, from := FallbackLyrics(context.Background(), NewRegistry(netease, kuwo), []string{"netease", "kuwo"}, bili)
	if searched != "周杰伦 晴天" {
		t.Fatalf("searched %q", searched)
	}
	if from == nil || lrc != "[00:01.00]orig" {
		t.Fatalf("got lrc=%q from=%+v", lrc, from)
	}

	slow := &Fake{IDVal: "qq", SearchDelay: 6 * time.Second}
	start := time.Now()
	if lrc, _ := FallbackLyrics(context.Background(), NewRegistry(netease, slow), []string{"netease", "qq"}, bili); lrc != "[00:01.00]orig" || time.Since(start) > 4*time.Second {
		t.Fatalf("slow platform blocked fallback: lrc=%q after %v", lrc, time.Since(start))
	}

	bili.Duration = 2584 // a whole compilation: no single song's lyrics fit
	if lrc, _ := FallbackLyrics(context.Background(), NewRegistry(netease, kuwo), []string{"netease", "kuwo"}, bili); lrc != "" {
		t.Fatalf("compilation should get no lyrics, got %q", lrc)
	}
}
