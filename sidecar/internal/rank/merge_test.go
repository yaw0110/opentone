package rank

import (
	"slices"
	"testing"

	"github.com/yaw0110/opentone/sidecar/internal/util"
)

func playable(name, artist, source string, ok bool) util.Song {
	s := song(name, artist, source)
	s.Playable = ok
	return s
}

func TestNormalizeTitle(t *testing.T) {
	if NormalizeTitle("晴天 (Live)") != NormalizeTitle("晴天") {
		t.Fatalf("%q vs %q", NormalizeTitle("晴天 (Live)"), NormalizeTitle("晴天"))
	}
	if NormalizeTitle("晴天（伴奏）") != "晴天" {
		t.Fatalf("%q", NormalizeTitle("晴天（伴奏）"))
	}
}

func TestMergeDuplicatesSameTitle(t *testing.T) {
	a := playable("晴天", "周杰伦", "qq", false)
	b := playable("晴天", "周杰伦", "kuwo", true)
	merged := MergeDuplicates([]util.Song{a, b})
	if len(merged) != 1 {
		t.Fatalf("len %d", len(merged))
	}
	if !slices.Equal(merged[0].Platforms, []string{"qq", "kuwo"}) {
		t.Fatalf("platforms %v", merged[0].Platforms)
	}
	if merged[0].Source != "kuwo" || !merged[0].Playable {
		t.Fatalf("primary %+v", merged[0].Song)
	}
	if len(merged[0].Sources) != 2 {
		t.Fatalf("sources %d", len(merged[0].Sources))
	}
	groups := MergeGroups([]util.Song{a, b})
	if len(groups) != 1 || !slices.Equal(groups[0], []int{1, 0}) {
		t.Fatalf("groups %v", groups)
	}
}

func TestMergeDuplicatesDistinctKeys(t *testing.T) {
	a := playable("晴天", "周杰伦", "qq", true)
	b := playable("七里香", "周杰伦", "qq", true)
	if MergeKey(a) == MergeKey(b) {
		t.Fatal("keys equal")
	}
	if got := MergeDuplicates([]util.Song{a, b}); len(got) != 2 {
		t.Fatalf("len %d", len(got))
	}
}

func TestGoldenMergeChinese(t *testing.T) {
	a := playable("晴天 (Live)", "周杰伦", "qq", false)
	b := playable("晴天", "周杰伦", "netease", true)
	c := playable("晴天（伴奏）", "周杰伦", "kuwo", true)
	d := playable("晴天", "周杰伦、温岚", "kugou", true)
	merged := MergeDuplicates([]util.Song{a, b, c, d})
	if len(merged) != 2 {
		t.Fatalf("len %d", len(merged))
	}
	if merged[0].Source != "netease" || !merged[0].Playable {
		t.Fatalf("primary %s playable %v", merged[0].Source, merged[0].Playable)
	}
	if !slices.Equal(merged[0].Platforms, []string{"qq", "netease", "kuwo"}) {
		t.Fatalf("platforms %v", merged[0].Platforms)
	}
	if merged[1].Source != "kugou" || merged[1].Artist != "周杰伦、温岚" {
		t.Fatalf("second %+v", merged[1].Song)
	}
	// A later unplayable duplicate does not take the primary.
	e := playable("晴天", "周杰伦", "migu", false)
	again := MergeDuplicates([]util.Song{b, e})
	if again[0].Source != "netease" {
		t.Fatalf("kept %s", again[0].Source)
	}
}
