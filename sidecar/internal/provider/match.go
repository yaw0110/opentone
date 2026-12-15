package provider

import (
	"context"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/yaw0110/opentone/sidecar/internal/rank"

	"github.com/yaw0110/opentone/sidecar/internal/model"
)

var (
	parenRe = regexp.MustCompile(`[（(][^）)]*[）)]`)
	spaceRe = regexp.MustCompile(`\s+`)
)

// A candidate carrying one of these is not the song itself — no vocals, or only an excerpt —
// so it is never offered as a substitute unless the song asked for is one too.
var notTheSongTokens = []string{
	"伴奏", "纯音乐", "instrumental", "karaoke", "ktv", "off vocal", "消音", "无人声", "片段", "试听",
}

func hasAny(name string, tokens []string) bool {
	lower := strings.ToLower(name)
	for _, t := range tokens {
		if strings.Contains(lower, t) {
			return true
		}
	}
	return false
}

// NormalizeTitle strips parenthetical modifiers (Live/伴奏/DJ…) and lowercases for compare.
func NormalizeTitle(name string) string {
	s := strings.ToLower(strings.TrimSpace(name))
	s = parenRe.ReplaceAllString(s, "")
	s = spaceRe.ReplaceAllString(s, "")
	return s
}

func splitArtists(artist string) []string {
	fields := strings.FieldsFunc(artist, func(r rune) bool {
		switch r {
		case ',', '、', '/', '|', ';', '；', '&', '＆':
			return true
		}
		return unicode.IsSpace(r)
	})
	out := make([]string, 0, len(fields))
	seen := map[string]bool{}
	for _, f := range fields {
		f = strings.ToLower(strings.TrimSpace(f))
		if f == "" || seen[f] {
			continue
		}
		seen[f] = true
		out = append(out, f)
	}
	return out
}

// AutoSubstituteMinScore is the bar for playing a candidate in place of a song
// the platform will not play: same title (100) and a shared artist (50).
// Weaker matches, and non-original recordings of an original, stay listed for a person to pick.
const AutoSubstituteMinScore = 150

// ScoreMatch scores a candidate against a query song. Higher is better; <0 means reject.
func ScoreMatch(query, cand model.Song) int {
	qn := NormalizeTitle(query.Name)
	cn := NormalizeTitle(cand.Name)
	if qn == "" || cn == "" {
		return -1
	}
	if hasAny(cand.Name, notTheSongTokens) && !hasAny(query.Name, notTheSongTokens) {
		return -1
	}
	score := 0
	if qn == cn {
		score += 100
	} else if strings.Contains(cn, qn) || strings.Contains(qn, cn) {
		score += 60
	} else {
		return -1
	}

	qArtists := splitArtists(query.Artist)
	cArtists := splitArtists(cand.Artist)
	overlap := 0
	for _, a := range qArtists {
		for _, b := range cArtists {
			if a == b || strings.Contains(a, b) || strings.Contains(b, a) {
				overlap++
				break
			}
		}
	}
	if overlap > 0 {
		score += 40 + 10*overlap
	} else if len(qArtists) > 0 && len(cArtists) > 0 {
		score -= 30
	}

	if query.Duration > 0 && cand.Duration > 0 {
		diff := query.Duration - cand.Duration
		if diff < 0 {
			diff = -diff
		}
		if diff <= 5 {
			score += 20
		} else if diff <= 15 {
			score += 5
		} else {
			score -= 10
		}
	}

	// Non-original recordings of an original stay selectable (换版本 / 待映射 can
	// still offer them) but must not clear AutoSubstituteMinScore. A flat -50
	// cannot guarantee that: each shared artist adds another 10.
	if rank.NotOriginalRecording(query.Name, cand.Name) {
		score -= 50
		if score >= AutoSubstituteMinScore {
			score = AutoSubstituteMinScore - 1
		}
	}
	if rank.NotOriginalRecording(cand.Name, query.Name) {
		score -= 20
	}

	if !songPlayable(cand) {
		return -1
	}
	return score
}

// MatchCandidate is a scored alternate source.
type MatchCandidate struct {
	Song  model.Song `json:"-"`
	Score int        `json:"score"`
}

// Match finds playable alternates on other platforms, searching them concurrently until ctx
// ends (the API gives it 5s; a nil ctx gets 10s).
// allow, when non-nil, is the only platform ids that may be searched (still minus exclude
// and the song's own source). nil means every registered platform.
func Match(ctx context.Context, reg *Registry, song model.Song, exclude []string, allow []string) []MatchCandidate {
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
	}
	ex := map[string]bool{}
	for _, e := range exclude {
		ex[strings.TrimSpace(e)] = true
	}
	var allowSet map[string]bool
	if allow != nil {
		allowSet = map[string]bool{}
		for _, id := range allow {
			allowSet[strings.TrimSpace(id)] = true
		}
	}
	src := song.Source
	if src != "" {
		ex[src] = true
	}

	keyword := strings.TrimSpace(song.Name)
	if a := strings.TrimSpace(song.Artist); a != "" {
		// primary artist only
		parts := splitArtists(song.Artist)
		if len(parts) > 0 {
			keyword = song.Name + " " + parts[0]
		} else {
			keyword = song.Name + " " + a
		}
	}
	if keyword == "" {
		return nil
	}

	ch := make(chan MatchCandidate, 64)
	var wg sync.WaitGroup
	for _, p := range reg.All() {
		if ex[p.ID()] || !p.Caps().Search || (allowSet != nil && !allowSet[p.ID()]) {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			songs, _, err := p.Search(ctx, keyword, 1, 30)
			if err != nil {
				return
			}
			for _, s := range songs {
				if sc := ScoreMatch(song, s); sc >= 0 {
					select {
					case ch <- MatchCandidate{Song: s, Score: sc}:
					case <-ctx.Done():
						return
					}
				}
			}
		}()
	}
	go func() {
		wg.Wait()
		close(ch)
	}()

	out := make([]MatchCandidate, 0, 32)
	for c := range ch {
		out = append(out, c)
	}
	// sort by score desc
	for i := 0; i < len(out); i++ {
		for j := i + 1; j < len(out); j++ {
			if out[j].Score > out[i].Score {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
}
