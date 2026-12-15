package rank

import (
	"testing"

	"github.com/yaw0110/opentone/sidecar/internal/util"

	"github.com/yaw0110/opentone/sidecar/internal/model"
)

func names(songs []util.Song) []string {
	out := make([]string, len(songs))
	for i, s := range songs {
		out[i] = s.Name
	}
	return out
}

func TestByPreference(t *testing.T) {
	in := []util.Song{
		{Song: model.Song{Name: "晴天 (Live)"}},
		{Song: model.Song{Name: "晴天 (伴奏)"}},
		{Song: model.Song{Name: "晴天 (国风R&B版)"}},
		{Song: model.Song{Name: "晴天"}},
		{Song: model.Song{Name: "晴天 片段"}},
		{Song: model.Song{Name: "晴天"}, Platform: "qq"},
	}
	got := names(ByPreference("晴天 周杰伦", PreferStudio, in))
	want := []string{"晴天", "晴天", "晴天 (国风R&B版)", "晴天 (Live)", "晴天 (伴奏)", "晴天 片段"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("studio %v", got)
		}
	}
	if got := ByPreference("晴天", PreferLive, in); got[0].Name != "晴天 (Live)" || got[1].Name != "晴天 (伴奏)" {
		t.Fatalf("live %v", names(got))
	}
	if got := ByPreference("晴天", PreferAny, in); got[0].Name != "晴天 (Live)" || got[5].Platform != "qq" {
		t.Fatalf("any %v", names(got))
	}
	// asking for the live version in the query itself is not penalised under studio
	if got := ByPreference("晴天 live", PreferStudio, in[:2]); got[0].Name != "晴天 (Live)" {
		t.Fatalf("query live %v", names(got))
	}
	if in[0].Name != "晴天 (Live)" {
		t.Fatal("input modified")
	}
	u := func(artist string) util.Song { return util.Song{Song: model.Song{Name: "安河桥", Artist: artist}} }
	if !ArtistInQuery("安河桥 宋冬野", u("宋冬野")) || !ArtistInQuery("安河桥 宋冬野", u("Zizi, 宋冬野")) ||
		ArtistInQuery("安河桥 宋冬野", u("马也_Crabbit")) || ArtistInQuery("安河桥", u("宋冬野")) {
		t.Fatal("ArtistInQuery")
	}
	festival := util.Song{Song: model.Song{Name: "平凡之路", Album: "2016北京理想音乐节（Live）"}}
	studio := util.Song{Song: model.Song{Name: "平凡之路", Album: "猎户星座"}}
	if got := ByPreference("平凡之路 朴树", PreferStudio, []util.Song{festival, studio}); got[0].Album != "猎户星座" {
		t.Fatal("live album first under studio")
	}
	if got := ByPreference("平凡之路 朴树", PreferLive, []util.Song{studio, festival}); got[0].Album != festival.Album {
		t.Fatal("live album not first under live")
	}
	if OriginalScore("起风了", "起风了 (Acoustic)") != 0.5 || OriginalScore("起风了 acoustic", "起风了 (Acoustic)") != 1 {
		t.Fatal("acoustic is an alternate version")
	}
	if OriginalScore("安河桥", "安河桥（翻自 宋冬野）") != 0 {
		t.Fatal("翻自 is a cover")
	}
	if !ValidPrefer("studio") || ValidPrefer("remix") || !IsLive("演唱会版") {
		t.Fatal("helpers")
	}
}
