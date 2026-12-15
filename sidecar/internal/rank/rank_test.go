package rank

import (
	"math"
	"slices"
	"testing"

	"github.com/yaw0110/opentone/sidecar/internal/util"

	"github.com/yaw0110/opentone/sidecar/internal/model"
)

func song(name, artist, source string) util.Song {
	return util.Song{Song: model.Song{ID: source + ":" + name + ":" + artist, Name: name, Artist: artist, Source: source}}
}

func TestTitleSimilarity(t *testing.T) {
	exact := TitleSimilarity("晴天", song("晴天", "周杰伦", "qq"))
	withArtist := TitleSimilarity("晴天 周杰伦", song("晴天", "周杰伦", "qq"))
	video := TitleSimilarity("晴天", song("【周杰伦】精选合集 - 001.周杰伦-晴天", "UP主", "bilibili"))
	other := TitleSimilarity("晴天", song("七里香", "周杰伦", "qq"))
	if exact != 1 || withArtist != 1 {
		t.Fatalf("exact %v withArtist %v", exact, withArtist)
	}
	if video <= 0.75 || video >= 1 {
		t.Fatalf("video %v", video)
	}
	if other != 0 {
		t.Fatalf("other %v", other)
	}
}

func TestTitleSimilarityStandaloneMention(t *testing.T) {
	real := TitleSimilarity("晴天", song("周杰伦——《晴天》", "UP主", "bilibili"))
	incidental := TitleSimilarity("晴天", song("雨画晴天～针织背心少女", "UP主", "bilibili"))
	if real <= 0.8 {
		t.Fatalf("real %v", real)
	}
	if incidental >= 0.5 {
		t.Fatalf("incidental %v", incidental)
	}
}

func TestTitleSimilarityArtistOnly(t *testing.T) {
	if got := TitleSimilarity("晴天", song("老弟别呲牙", "晴天", "netease")); got != 0.5 {
		t.Fatalf("artist only %v", got)
	}
	if got := TitleSimilarity("周杰伦", song("七里香", "周杰伦", "qq")); got != 0.5 {
		t.Fatalf("artist name %v", got)
	}
}

func TestTitleSimilarityVersionedQuery(t *testing.T) {
	if got := TitleSimilarity("永不失联的爱 国风R&B版", song("永不失联的爱 (国风R&B版)", "周兴哲", "netease")); got != 1 {
		t.Fatalf("versioned %v", got)
	}
}

func TestOriginalScore(t *testing.T) {
	if OriginalScore("晴天", "晴天") != 1 {
		t.Fatal("plain")
	}
	for _, name := range []string{
		"晴天 (Live)", "晴天 (伴奏)", "晴天 (DJ版)", "晴天｜Cover 周杰伦",
		"【吉他指弹】晴天", "永不失联的爱【周兴哲】动态鼓谱", "循环歌曲《晴天》",
		"稻香+简单爱+晴天+七里香 (网友改编)", "【口琴】永不失联的爱",
	} {
		if got := OriginalScore("晴天", name); got != 0 {
			t.Fatalf("%q -> %v", name, got)
		}
	}
	if OriginalScore("晴天 live", "晴天 (Live)") != 1 {
		t.Fatal("query asks for live")
	}
	if OriginalScore("Alive", "Alive") != 1 {
		t.Fatal("Alive")
	}
	if OriginalScore("晴天 合集", "周杰伦合集") != 1 {
		t.Fatal("query asks for 合集")
	}
}

func TestOriginalScoreAlternateVersion(t *testing.T) {
	if got := OriginalScore("永不失联的爱", "永不失联的爱 (国风R&B版)"); got != 0.5 {
		t.Fatalf("half %v", got)
	}
	if got := OriginalScore("永不失联的爱 国风R&B版", "永不失联的爱 (国风R&B版)"); got != 1 {
		t.Fatalf("query names version %v", got)
	}
}

func TestPlatformScoreLinear(t *testing.T) {
	order := []string{"bilibili", "joox", "netease", "qq"}
	if PlatformScore("bilibili", order) != 1 {
		t.Fatal("first")
	}
	if PlatformScore("qq", order) != 0 {
		t.Fatal("last")
	}
	if math.Abs(PlatformScore("netease", order)-1.0/3) > 1e-9 {
		t.Fatalf("netease %v", PlatformScore("netease", order))
	}
	if PlatformScore("unknown", order) != 0 {
		t.Fatal("unknown")
	}
}

func TestRankSongsPrefersOriginalOnPreferredPlatform(t *testing.T) {
	order := []string{"bilibili", "joox", "netease", "qq"}
	qq := []util.Song{song("晴天 (Live)", "周杰伦", "qq"), song("晴天", "周杰伦", "qq")}
	netease := []util.Song{song("晴天", "周杰伦", "netease"), song("晴天 (伴奏)", "周杰伦", "netease")}
	bili := []util.Song{song("晴天 吉他教学", "UP主", "bilibili")}
	ranked := RankSongs([][]util.Song{qq, netease, bili}, "晴天", order)
	ids := make([]string, len(ranked))
	for i, s := range ranked {
		ids[i] = s.ID
	}
	if ids[0] != "netease:晴天:周杰伦" || ids[1] != "qq:晴天:周杰伦" {
		t.Fatalf("head %v", ids)
	}
	last := append([]string(nil), ids[len(ids)-2:]...)
	slices.Sort(last)
	want := []string{"netease:晴天 (伴奏):周杰伦", "qq:晴天 (Live):周杰伦"}
	if !slices.Equal(last, want) {
		t.Fatalf("tail %v", last)
	}
}

func TestRankSongsConsensusArtist(t *testing.T) {
	netease := []util.Song{
		song("晴天", "RyaVocal", "netease"), song("晴天", "舟子", "netease"), song("晴天", "周杰伦", "netease"),
	}
	kugou := []util.Song{song("晴天", "周杰伦", "kugou")}
	kuwo := []util.Song{song("晴天", "周杰伦", "kuwo"), song("晴天", "RyaVocal", "kuwo")}
	migu := []util.Song{song("晴天", "周杰伦&某人", "migu")}
	ranked := RankSongs([][]util.Song{netease, kugou, kuwo, migu}, "晴天", []string{"netease", "kugou", "kuwo", "migu"})
	head := make([]string, 4)
	for i := range head {
		head[i] = ranked[i].Artist
	}
	wantHead := []string{"周杰伦", "周杰伦", "周杰伦", "周杰伦&某人"}
	if !slices.Equal(head, wantHead) {
		t.Fatalf("head artists %v", head)
	}
	rest := make([]string, 0)
	for _, s := range ranked[4:] {
		rest = append(rest, s.Artist)
	}
	slices.Sort(rest)
	if !slices.Equal(rest, []string{"RyaVocal", "RyaVocal", "舟子"}) {
		t.Fatalf("covers %v", rest)
	}
}

func TestRankSongsLongVideoIsCompilation(t *testing.T) {
	order := []string{"bilibili", "joox", "netease", "qq"}
	loop := song("周杰伦《晴天》", "UP主", "bilibili")
	loop.Duration = 40 * 60
	real := song("周杰伦《晴天》", "UP主2", "bilibili")
	real.Duration = 270
	got := RankSongs([][]util.Song{{loop, real}}, "晴天", order)
	if got[0].ID != real.ID {
		t.Fatalf("first %s", got[0].ID)
	}
}

func TestRankSongsPlatformBreaksTies(t *testing.T) {
	order := []string{"bilibili", "joox", "netease", "qq"}
	a := []util.Song{song("晴天", "周杰伦", "qq")}
	b := []util.Song{song("晴天", "周杰伦", "joox")}
	if got := RankSongs([][]util.Song{a, b}, "晴天", order); got[0].Source != "joox" {
		t.Fatalf("first %s", got[0].Source)
	}
}

func TestGoldenMixedTitles(t *testing.T) {
	cases := []struct {
		query, name     string
		title, original float64
	}{
		{"晴天", "Hello-晴天", 0.85, 1},
		{"晴天", "Hello晴天", 0.45, 1},
		{"晴天", "Hello 晴天 (Live)", 0.85, 0},
		{"晴天", "周杰伦——《晴天》", 0.85, 1},
		{"晴天", "雨画晴天～针织背心少女", 0.45, 1},
		{"七里香 周杰伦", "七里香", 1, 1},
	}
	for _, c := range cases {
		s := song(c.name, "周杰伦", "netease")
		if c.query == "七里香 周杰伦" {
			s.Artist = "周杰伦"
			s.Name = "七里香"
		}
		if got := TitleSimilarity(c.query, s); math.Abs(got-c.title) > 1e-9 {
			t.Fatalf("title %q %q = %v want %v", c.query, s.Name, got, c.title)
		}
		if got := OriginalScore(c.query, s.Name); got != c.original {
			t.Fatalf("original %q %q = %v want %v", c.query, s.Name, got, c.original)
		}
	}
}

func TestGoldenMixedRankOrder(t *testing.T) {
	lists := [][]util.Song{
		{song("Hello晴天", "某人", "bilibili"), song("晴天 (Live)", "周杰伦", "bilibili")},
		{song("晴天", "周杰伦", "netease")},
		{song("晴天", "Cover人", "qq")},
	}
	got := RankSongs(lists, "晴天", []string{"netease", "qq", "bilibili"})
	// Exact title first (original, then a cross-platform cover), then a glued
	// "Hello晴天", then the live recording.
	want := []string{
		"netease:晴天:周杰伦",
		"qq:晴天:Cover人",
		"bilibili:Hello晴天:某人",
		"bilibili:晴天 (Live):周杰伦",
	}
	gotIDs := make([]string, len(got))
	for i, s := range got {
		gotIDs[i] = s.ID
	}
	if !slices.Equal(gotIDs, want) {
		t.Fatalf("order %v", gotIDs)
	}
}

func TestDemotedSortAfterUndemoted(t *testing.T) {
	a := song("晴天", "周杰伦", "netease")
	b := song("七里香", "周杰伦", "qq")
	c := song("晴天", "周杰伦", "kuwo")
	demoted := map[string]bool{hitKey(a): true, hitKey(c): true}
	hits := rankHits([][]util.Song{{a, b, c}}, "晴天", []string{"netease", "qq", "kuwo"}, demoted)
	var ids []string
	for _, h := range hits {
		ids = append(ids, h.song.ID)
	}
	// b is not demoted, so it leads. a outranks c and both stay in that order at the end.
	want := []string{b.ID, a.ID, c.ID}
	if !slices.Equal(ids, want) {
		t.Fatalf("got %v want %v", ids, want)
	}
}
