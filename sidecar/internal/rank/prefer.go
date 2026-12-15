package rank

import (
	"sort"
	"strings"

	"github.com/yaw0110/opentone/sidecar/internal/util"
)

// Version preferences a caller can ask for (find_songs' prefer).
const (
	PreferStudio = "studio" // the original studio recording first (default)
	PreferLive   = "live"   // live recordings first
	PreferAny    = "any"    // keep the rank order
)

// ValidPrefer reports whether p is one of the preferences above.
func ValidPrefer(p string) bool {
	return p == PreferStudio || p == PreferLive || p == PreferAny
}

// IsLive reports whether name marks a live recording (现场, 演唱会, Live).
func IsLive(name string) bool { return notOriginal[0].MatchString(name) }

// liveRecording: the title or the album marks a live recording
// ("平凡之路" on 「2016北京理想音乐节（Live）」).
func liveRecording(s util.Song) bool { return IsLive(s.Name) || IsLive(s.Album) }

// PreferenceScore is how well a version fits the preference; higher sorts first.
//   - studio: OriginalScore of the title (1 original, 0.5 official alternate,
//     0 live / DJ / 翻唱 / 伴奏 / 片段 …), the same list search ranking uses;
//     also 0 when only the album says live, unless the query asks for live.
//   - live: 1 for a live recording (title or album), else 0.
//   - any: always 0 (rank order stands).
func PreferenceScore(query, prefer string, s util.Song) float64 {
	switch prefer {
	case PreferLive:
		if liveRecording(s) {
			return 1
		}
		return 0
	case PreferAny:
		return 0
	default:
		if IsLive(s.Album) && !IsLive(query) {
			return 0
		}
		return OriginalScore(query, s.Name)
	}
}

// ArtistInQuery reports whether one of the song's artists is named in the
// query ("安河桥 宋冬野"). A query without an artist matches nothing.
func ArtistInQuery(query string, s util.Song) bool {
	q := squash(query)
	for _, a := range artistKeys(s) {
		if len([]rune(a)) >= 2 && strings.Contains(q, a) {
			return true
		}
	}
	return false
}

// ByPreference reorders songs (already in rank order) so versions that fit
// the preference come first. Stable: inside the same score the rank order and
// the playable-first order are kept. The input is not modified.
func ByPreference(query, prefer string, songs []util.Song) []util.Song {
	out := append([]util.Song(nil), songs...)
	if prefer == PreferAny {
		return out
	}
	score := make([]float64, len(out))
	for i, s := range out {
		score[i] = PreferenceScore(query, prefer, s)
	}
	idx := make([]int, len(out))
	for i := range idx {
		idx[i] = i
	}
	sort.SliceStable(idx, func(a, b int) bool { return score[idx[a]] > score[idx[b]] })
	sorted := make([]util.Song, len(out))
	for i, j := range idx {
		sorted[i] = out[j]
	}
	return sorted
}
