package provider

import (
	"context"
	"html"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/yaw0110/opentone/sidecar/internal/rank"

	"github.com/yaw0110/opentone/sidecar/internal/model"
)

// maxLyricSources caps how many other sources one lyrics fallback searches.
const maxLyricSources = 4

// videoTitleSources name songs after the video they come from, so LyricsQuery cleans those titles.
var videoTitleSources = map[string]bool{"bilibili": true}

var (
	lrcTimeRe   = regexp.MustCompile(`\[\d{1,2}:\d{2}`)
	bracketRe   = regexp.MustCompile(`【[^】]*】|\[[^\]]*\]|「[^」]*」|『[^』]*』`)
	bookTitleRe = regexp.MustCompile(`《([^》]+)》`)
	trackNoRe   = regexp.MustCompile(`^\d{1,3}[.、_\s-]+`)
	hashtagRe   = regexp.MustCompile(`#\S+`)
	// Camera/editor file names that bilibili uploaders leave as part titles, e.g. "VN20260119_154128".
	junkPartRe = regexp.MustCompile(`^(?i:lv|vn|vid|img)?[_\s]*\d[\d_\s]*$`)
)

// HasSyncedLyrics reports whether lrc carries LRC timestamps (plain text lyrics can't scroll).
func HasSyncedLyrics(lrc string) bool {
	return lrcTimeRe.MatchString(lrc)
}

// LyricsQuery derives a search keyword and the text candidates are matched against.
// Video sites name songs after the video ("【周杰伦】50首精选合集 - 001.周杰伦-晴天"), so those get cleaned.
func LyricsQuery(s model.Song) (keyword, context string) {
	name := html.UnescapeString(strings.TrimSpace(s.Name))
	context = name + " " + s.Artist
	if !videoTitleSources[s.Source] {
		keyword = name
		if a := splitArtists(s.Artist); len(a) > 0 {
			keyword += " " + a[0]
		}
		return keyword, context
	}
	parts := strings.Split(name, " - ")
	kw := parts[0]
	if len(parts) > 1 {
		if last := strings.TrimSpace(parts[len(parts)-1]); !junkPartRe.MatchString(last) {
			kw = last
		}
	}
	if m := bookTitleRe.FindStringSubmatch(kw); m != nil {
		kw = m[1]
	}
	// Text before the first bar; a title that is empty or only bars has no keyword (D-02).
	segs := strings.FieldsFunc(kw, func(r rune) bool { return r == '|' || r == '｜' })
	if len(segs) == 0 {
		return "", context
	}
	kw = segs[0]
	kw = bracketRe.ReplaceAllString(kw, " ")
	kw = hashtagRe.ReplaceAllString(kw, " ")
	kw = trackNoRe.ReplaceAllString(strings.TrimSpace(kw), "")
	kw = strings.NewReplacer("-", " ", "—", " ", "/", " ").Replace(kw)
	return strings.Join(strings.Fields(kw), " "), context
}

func compact(s string) string {
	return strings.ToLower(spaceRe.ReplaceAllString(s, ""))
}

// confidentLyricsScore = title + artist + duration within 5s all agree; no need to wait for other platforms.
const confidentLyricsScore = 180

// scoreLyricsCandidate: the candidate title must appear in the query text; artist and duration refine.
// Unlike ScoreMatch, playability doesn't matter (VIP songs still have lyrics).
func scoreLyricsCandidate(context string, duration int, c model.Song) int {
	ctx := compact(context)
	cn := NormalizeTitle(c.Name)
	if utf8.RuneCountInString(cn) < 2 || !strings.Contains(ctx, cn) {
		return -1
	}
	score := 100 + 2*utf8.RuneCountInString(cn)
	for _, a := range splitArtists(c.Artist) {
		if strings.Contains(ctx, compact(a)) {
			score += 50
			break
		}
	}
	if duration > 0 && c.Duration > 0 {
		diff := duration - c.Duration
		if diff < 0 {
			diff = -diff
		}
		switch {
		case diff > 60:
			return -1 // e.g. a 40-minute compilation
		case diff <= 5:
			score += 30
		case diff <= 15:
			score += 10
		default:
			score -= 10
		}
	}
	if rank.NotOriginalRecording(context, c.Name) {
		score -= 50
	}
	return score
}

type lyricsHit struct {
	lrc   string
	song  model.Song
	score int
	rank  int
}

// bestLyricsFrom searches one platform and returns its best-scoring candidate that has synced lyrics.
func bestLyricsFrom(ctx context.Context, p Provider, keyword, text string, duration, rank int) *lyricsHit {
	songs, _, err := p.Search(ctx, keyword, 1, 10)
	if err != nil {
		return nil
	}
	var hits []lyricsHit
	for _, s := range songs {
		if sc := scoreLyricsCandidate(text, duration, s); sc >= 0 {
			hits = append(hits, lyricsHit{song: s, score: sc, rank: rank})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].score > hits[j].score })
	for i := 0; i < len(hits) && i < 2; i++ {
		if l, err := p.Lyrics(&hits[i].song); err == nil && HasSyncedLyrics(l) {
			hits[i].lrc = l
			return &hits[i]
		}
	}
	return nil
}

// FallbackLyrics finds synced lyrics for song on another source. sources is the user's enabled
// sources, highest priority first; the first maxLyricSources that can search and give lyrics are
// asked. Returns "" if nothing fits.
func FallbackLyrics(ctx context.Context, reg *Registry, sources []string, song model.Song) (lrc string, from *model.Song) {
	keyword, text := LyricsQuery(song)
	if keyword == "" {
		return "", nil
	}
	// Don't let one slow platform hold up the others.
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	ch := make(chan *lyricsHit, maxLyricSources)
	n := 0
	for _, id := range sources {
		if n == maxLyricSources {
			break
		}
		p, ok := reg.Get(id)
		if !ok || id == song.Source || !p.Caps().Search || !p.Caps().Lyrics {
			continue
		}
		rank := n
		n++
		go func() { ch <- bestLyricsFrom(ctx, p, keyword, text, song.Duration, rank) }()
	}
	var best *lyricsHit
collect:
	for ; n > 0; n-- {
		select {
		case <-ctx.Done():
			break collect
		case h := <-ch:
			if h != nil && (best == nil || h.score > best.score || h.score == best.score && h.rank < best.rank) {
				best = h
			}
			if best != nil && best.score >= confidentLyricsScore {
				break collect
			}
		}
	}
	if best == nil {
		return "", nil
	}
	return best.lrc, &best.song
}
