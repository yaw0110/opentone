package rank

import (
	"sort"
	"strings"

	"github.com/yaw0110/opentone/sidecar/internal/util"
)

// NormalizeTitle strips parenthetical modifiers, lowercases, and drops whitespace.
func NormalizeTitle(name string) string {
	s := strings.ToLower(name)
	s = parenRe.ReplaceAllString(s, "")
	s = spaceRe.ReplaceAllString(s, "")
	return strings.TrimSpace(s)
}

// NormalizeArtist lowercases and turns artist separators into single spaces.
func NormalizeArtist(artist string) string {
	s := strings.ToLower(artist)
	s = artistSep.ReplaceAllString(s, " ")
	s = spaceRe.ReplaceAllString(s, " ")
	return strings.TrimSpace(s)
}

// MergeKey is the duplicate identity: normalized title + artist.
func MergeKey(song util.Song) string {
	return NormalizeTitle(song.Name) + "|" + NormalizeArtist(song.Artist)
}

// Merged is the primary song plus every duplicate, primary fields copied from the
// preferred row (playable replaces unplayable). Sources stay in encounter order.
type Merged struct {
	util.Song
	Sources   []util.Song
	Platforms []string
}

// MergeGroups partitions songs that are already in rank order.
// Each group lists indexes into songs; the first index is the primary.
// Group order is the order the key was first seen.
//
// Playable is a bool on the wire (the API always sends it). A playable row
// replaces an unplayable primary. JS also treated a missing playable as
// "not false"; that third state does not exist here.
func MergeGroups(songs []util.Song) [][]int {
	order := make([]string, 0)
	groups := map[string][]int{}
	primary := map[string]util.Song{}
	for i, s := range songs {
		k := MergeKey(s)
		g := groups[k]
		if g == nil {
			groups[k] = []int{i}
			primary[k] = s
			order = append(order, k)
			continue
		}
		g = append(g, i)
		if s.Playable && !primary[k].Playable {
			copy(g[1:], g[:len(g)-1])
			g[0] = i
			primary[k] = s
		}
		groups[k] = g
	}
	out := make([][]int, 0, len(order))
	for _, k := range order {
		out = append(out, groups[k])
	}
	return out
}

// MergeDuplicates merges songs with the same normalized title and artist.
func MergeDuplicates(songs []util.Song) []Merged {
	groups := MergeGroups(songs)
	out := make([]Merged, 0, len(groups))
	for _, g := range groups {
		if len(g) == 0 {
			continue
		}
		enc := append([]int(nil), g...)
		sort.Ints(enc)
		sources := make([]util.Song, len(enc))
		plats := make([]string, 0, len(enc))
		seen := map[string]bool{}
		for i, idx := range enc {
			sources[i] = songs[idx]
			p := platformOf(songs[idx])
			if !seen[p] {
				seen[p] = true
				plats = append(plats, p)
			}
		}
		out = append(out, Merged{Song: songs[g[0]], Sources: sources, Platforms: plats})
	}
	return out
}
