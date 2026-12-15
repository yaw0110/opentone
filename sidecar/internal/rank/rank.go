// Package rank scores and orders search hits. It is the only place the order is decided; the
// frontend assembles results by the rank the API returns (the old app/src/utils/rank.ts is gone, R-30).
package rank

import (
	"encoding/json"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode"

	"github.com/yaw0110/opentone/sidecar/internal/util"
)

// Weights is a perfect song: title 50 + original 30 + platform 20.
var Weights = struct {
	Title    int `json:"title"`
	Original int `json:"original"`
	Platform int `json:"platform"`
}{Title: 50, Original: 30, Platform: 20}

// Versions that aren't the original recording. Skipped when the query itself asks for them.
var notOriginal = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\blive\b|现场|演唱会`),
	regexp.MustCompile(`(?i)伴奏|纯音乐|instrumental|karaoke|ktv`),
	regexp.MustCompile(`(?i)\bdj`),
	regexp.MustCompile(`(?i)翻唱|翻自|\bcover\b|原唱`), // "晴天 (原唱 周杰伦)", "安河桥（翻自 宋冬野）" are covers
	regexp.MustCompile(`(?i)remix|混音`),
	regexp.MustCompile(`片段|铃声`),
	regexp.MustCompile(`(?i)加速|降调|升调|慢速|0\.\d+x`),
	regexp.MustCompile(`教学|教程|[曲鼓琴]谱|弹唱|指弹|演奏|独奏|钢琴|吉他|古筝|尤克里里|口琴|小提琴|二胡|笛子|萨克斯|琵琶|卡林巴`),
	regexp.MustCompile(`(?i)直拍|饭拍|\b8d\b|环绕`),
	regexp.MustCompile(`(?i)循环|合集|串烧|连播|medley|mashup|\+.+\+`),
}

// "(国风R&B版)", "(Acoustic Ver.)", "(Acoustic)": an official re-arrangement, half penalty.
var versionRe = regexp.MustCompile(`(?i)版\)|版）|改编|\bver\b|version|\bacoustic\b|不插电`)

var (
	parenRe   = regexp.MustCompile(`[（(][^）)]*[）)]`)
	banRe     = regexp.MustCompile(`版`)
	spaceRe   = regexp.MustCompile(`\s+`)
	squashRe  = regexp.MustCompile(`[\s\pP\pS]+`)
	artistSep = regexp.MustCompile(`[,、/|;；&＆]+`)
)

// Longer than any normal song: a loop or compilation, not the track itself.
const maxSongSeconds = 15 * 60

// Low enough that a likely cover (loses 21 points) can't overtake the original on platform priority (max 20).
const coverCredit = 0.3

const artistOnly = 0.5

func squash(s string) string {
	return squashRe.ReplaceAllString(strings.ToLower(s), "")
}

func bigrams(chars []rune) map[string]int {
	m := map[string]int{}
	for i := 0; i < len(chars)-1; i++ {
		m[string(chars[i:i+2])]++
	}
	return m
}

// dice is Sørensen–Dice over character bigrams (CJK without tokenizing).
func dice(a, b string) float64 {
	if a == b {
		return 1
	}
	ca, cb := []rune(a), []rune(b)
	if len(ca) < 2 || len(cb) < 2 {
		return 0
	}
	A, B := bigrams(ca), bigrams(cb)
	inter := 0
	for g, n := range A {
		bn := B[g]
		if n < bn {
			inter += n
		} else {
			inter += bn
		}
	}
	return (2 * float64(inter)) / float64(len(ca)-1+len(cb)-1)
}

func isWordChar(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsNumber(r)
}

// containsDelimited reports whether text contains q as its own unit:
// 《晴天》, "周杰伦-晴天", "晴天 (Live)" — not "雨画晴天～".
func containsDelimited(text, q string) bool {
	if q == "" {
		return false
	}
	tr, qr := []rune(text), []rune(q)
	n := len(qr)
	for i := 0; i+n <= len(tr); i++ {
		if string(tr[i:i+n]) != q {
			continue
		}
		beforeOK := i == 0 || !isWordChar(tr[i-1])
		afterOK := i+n == len(tr) || !isWordChar(tr[i+n])
		if beforeOK && afterOK {
			return true
		}
	}
	return false
}

func nameSim(query, name string) float64 {
	q, t := squash(query), squash(name)
	if q == "" || t == "" {
		return 0
	}
	if q == t {
		return 1
	}
	if strings.Contains(t, q) {
		// Long titles: only a standalone mention counts as a real match.
		if containsDelimited(strings.ToLower(name), strings.ToLower(strings.TrimSpace(query))) {
			return 0.85
		}
		return 0.45
	}
	if strings.Contains(q, t) {
		return 0.5 + (0.4*float64(len([]rune(t))))/float64(len([]rune(q)))
	}
	return 0.7 * dice(q, t)
}

func artistKeys(s util.Song) []string {
	parts := artistSep.Split(s.Artist, -1)
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if a := squash(p); a != "" {
			out = append(out, a)
		}
	}
	return out
}

// TitleSimilarity is how well query matches the song title ("晴天 周杰伦" may also name the artist).
func TitleSimilarity(query string, song util.Song) float64 {
	q := squash(query)
	artists := artistKeys(song)
	best := 0.0
	for _, name := range []string{song.Name, parenRe.ReplaceAllString(song.Name, " ")} {
		if s := nameSim(query, name); s > best {
			best = s
		}
		n := squash(name)
		for _, a := range artists {
			if q == n+a || q == a+n {
				return 1
			}
			if n != "" && strings.Contains(q, n) && strings.Contains(q, a) && best < 0.95 {
				best = 0.95
			}
		}
	}
	for _, a := range artists {
		if a == q && best < artistOnly {
			best = artistOnly
		}
	}
	return best
}

// NotOriginalRecording reports whether name carries a non-original marker
// (live, 环绕, 伴奏, 教学, …) that query does not. Search ranking and
// substitute scoring share this list.
func NotOriginalRecording(query, name string) bool {
	for _, re := range notOriginal {
		if re.MatchString(name) && !re.MatchString(query) {
			return true
		}
	}
	return false
}

// OriginalScore is 1 for the original recording, 0.5 for an official alternate version, 0 for live/伴奏/DJ/翻唱.
func OriginalScore(query, name string) float64 {
	if NotOriginalRecording(query, name) {
		return 0
	}
	if versionRe.MatchString(name) && !versionRe.MatchString(query) && !banRe.MatchString(query) {
		return 0.5
	}
	return 1
}

// PlatformScore is 1 for the first platform in order, linearly down to 0 for the last.
func PlatformScore(platform string, order []string) float64 {
	i := slices.Index(order, platform)
	if i < 0 {
		return 0
	}
	if len(order) > 1 {
		return 1 - float64(i)/float64(len(order)-1)
	}
	return 1
}

func platformOf(s util.Song) string {
	if s.Platform != "" {
		return s.Platform
	}
	return s.Source
}

func titleKey(s util.Song) string {
	return squash(NormalizeTitle(s.Name))
}

func originalArtistConsensus(songs []util.Song) func(util.Song) float64 {
	spread := map[string]map[string]map[string]struct{}{}
	for _, s := range songs {
		t := titleKey(s)
		byArtist := spread[t]
		if byArtist == nil {
			byArtist = map[string]map[string]struct{}{}
			spread[t] = byArtist
		}
		for _, a := range artistKeys(s) {
			plats := byArtist[a]
			if plats == nil {
				plats = map[string]struct{}{}
				byArtist[a] = plats
			}
			plats[platformOf(s)] = struct{}{}
		}
	}
	return func(s util.Song) float64 {
		byArtist := spread[titleKey(s)]
		if byArtist == nil {
			return 1
		}
		best := 0
		any := false
		for _, p := range byArtist {
			any = true
			if n := len(p); n > best {
				best = n
			}
		}
		if !any || best < 2 {
			return 1
		}
		mine := 0
		for _, a := range artistKeys(s) {
			if n := len(byArtist[a]); n > mine {
				mine = n
			}
		}
		if mine >= best {
			return 1
		}
		return coverCredit
	}
}

func songScore(query string, song util.Song, order []string, consensus func(util.Song) float64) float64 {
	orig := OriginalScore(query, song.Name) * consensus(song)
	if song.Duration > maxSongSeconds {
		orig = 0
	}
	return float64(Weights.Title)*TitleSimilarity(query, song) +
		float64(Weights.Original)*orig +
		float64(Weights.Platform)*PlatformScore(platformOf(song), order)
}

type hit struct {
	list, pos, pi int
	score         float64
	song          util.Song
}

func rankHits(lists [][]util.Song, query string, order []string, demoted map[string]bool) []hit {
	all := make([]util.Song, 0)
	for _, list := range lists {
		all = append(all, list...)
	}
	consensus := originalArtistConsensus(all)
	items := make([]hit, 0)
	for li, list := range lists {
		for pos, song := range list {
			pi := slices.Index(order, platformOf(song))
			if pi < 0 {
				pi = len(order)
			}
			items = append(items, hit{
				list: li, pos: pos, pi: pi,
				score: songScore(query, song, order, consensus),
				song:  song,
			})
		}
	}
	// Demoted hits sort after every other hit. Inside each group, ties keep
	// each platform's own order, then the user's platform order.
	sort.SliceStable(items, func(i, j int) bool {
		di, dj := demoted[hitKey(items[i].song)], demoted[hitKey(items[j].song)]
		if di != dj {
			return !di
		}
		if items[i].score != items[j].score {
			return items[i].score > items[j].score
		}
		if items[i].pos != items[j].pos {
			return items[i].pos < items[j].pos
		}
		return items[i].pi < items[j].pi
	})
	return items
}

// hitKey matches the song key filter rules use (source:id).
func hitKey(s util.Song) string {
	src := s.Source
	if src == "" {
		src = s.Platform
	}
	return src + ":" + s.ID
}

// RankSongs merges per-platform lists into one list sorted by song score.
func RankSongs(lists [][]util.Song, query string, order []string) []util.Song {
	hits := rankHits(lists, query, order, nil)
	out := make([]util.Song, len(hits))
	for i, h := range hits {
		out[i] = h.song
	}
	return out
}

// Ref is one ranked hit: the platform and the index into that platform's songs.
// JSON is ["netease", 0].
type Ref struct {
	Platform string
	Index    int
}

func (r Ref) MarshalJSON() ([]byte, error) {
	return json.Marshal([]any{r.Platform, r.Index})
}

// View is the rank payload on /api/search.
// Order is the global sort. Groups indexes Order; each group's first entry is the
// primary (playable preferred), and the groups themselves follow merge order.
type View struct {
	Order  []Ref   `json:"order"`
	Groups [][]int `json:"groups"`
}

// OrderRefs ranks lists (parallel to platforms) and attaches merge groups.
func OrderRefs(lists [][]util.Song, platforms []string, query string, order []string, demoted map[string]bool) View {
	hits := rankHits(lists, query, order, demoted)
	v := View{Order: make([]Ref, 0, len(hits))}
	songs := make([]util.Song, 0, len(hits))
	for _, h := range hits {
		plat := ""
		if h.list >= 0 && h.list < len(platforms) {
			plat = platforms[h.list]
		}
		v.Order = append(v.Order, Ref{Platform: plat, Index: h.pos})
		songs = append(songs, h.song)
	}
	v.Groups = MergeGroups(songs)
	return v
}
