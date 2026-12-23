// Command opentone-plugin-check loads a 音源插件 and exercises every capability it exports against the
// real network, the way OpenTone would call it: search (two pages), url (and the first bytes of the
// audio, fetched with the same guarded client and headers as playback), lyrics, toplists, playlists,
// albums, and the covers of each list. It is a tool for plugin authors (docs/PLUGIN-API.md §9); it contains no platform code.
//
//	go run ./cmd/opentone-plugin-check [-q 晴天] [-set key=value]... [-v] plugin.js
//
// The exit code is the number of failed checks.
package main

import (
	"context"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/yaw0110/opentone/sidecar/internal/model"

	"github.com/yaw0110/opentone/sidecar/internal/plugin"
	"github.com/yaw0110/opentone/sidecar/internal/provider"
)

type sets map[string]string

func (s sets) String() string { return fmt.Sprint(map[string]string(s)) }
func (s sets) Set(v string) error {
	k, val, ok := strings.Cut(v, "=")
	if !ok {
		return errors.New("want key=value")
	}
	s[k] = val
	return nil
}

type memKV struct {
	mu sync.Mutex
	m  map[string]string
}

func (k *memKV) Get(key string) (string, bool, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	v, ok := k.m[key]
	return v, ok, nil
}
func (k *memKV) Set(key, v string, _ time.Time) error {
	k.mu.Lock()
	k.m[key] = v
	k.mu.Unlock()
	return nil
}
func (k *memKV) Delete(key string) error {
	k.mu.Lock()
	delete(k.m, key)
	k.mu.Unlock()
	return nil
}
func (k *memKV) PrefixBytes(prefix string) (int, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	n := 0
	for key, v := range k.m {
		if strings.HasPrefix(key, prefix) {
			n += len(key) + len(v)
		}
	}
	return n, nil
}

var fails int

func report(ok bool, name, format string, a ...any) {
	tag := "PASS"
	if !ok {
		tag = "FAIL"
		fails++
	}
	fmt.Printf("%s %-22s %s\n", tag, name, fmt.Sprintf(format, a...))
}

func skip(name, why string) { fmt.Printf("SKIP %-22s %s\n", name, why) }

func main() {
	q := flag.String("q", "晴天", "search keyword")
	verbose := flag.Bool("v", false, "print plugin log lines")
	noAudio := flag.Bool("skip-audio", false, "do not fetch the first bytes of audio URLs")
	noCovers := flag.Bool("skip-covers", false, "do not check that rows have covers that load and are thumbnail-sized")
	source := flag.String("source", "", "check only this source id of a multi-source plugin")
	qualityList := flag.String("quality", ",high", "comma-separated qualities to ask url() for (\"\" = auto; low, standard, higher, high, lossless)")
	settings := sets{}
	flag.Var(settings, "set", "setting key=value (repeatable)")
	flag.Parse()
	if flag.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "usage: opentone-plugin-check [-q keyword] [-set key=value]... [-v] plugin.js")
		os.Exit(2)
	}
	b, err := os.ReadFile(flag.Arg(0))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	env := plugin.Env{
		KV:         &memKV{m: map[string]string{}},
		Setting:    func(_, key string) (string, bool) { v, ok := settings[key]; return v, ok },
		Platform:   "desktop",
		AppVersion: "plugin-check",
		Log: func(id, level, msg string) {
			if *verbose {
				fmt.Fprintf(os.Stderr, "  [%s %s] %s\n", id, level, msg)
			}
		},
	}
	pack, err := plugin.LoadPack(string(b), env)
	if err != nil {
		report(false, "load", "%v", err)
		os.Exit(1)
	}
	units := pack.Units
	if *source != "" {
		units = nil
		for _, u := range pack.Units {
			if u.ID == *source {
				units = []*plugin.Unit{u}
			}
		}
		if len(units) == 0 {
			fmt.Fprintf(os.Stderr, "no source %q in %s (it has: %s)\n", *source, pack.Header.ID, sourceIDs(pack))
			os.Exit(2)
		}
	}
	fmt.Printf("# %s %s (%s): %d source(s)\n", pack.Header.ID, pack.Header.Version, pack.Header.Name, len(units))
	for _, u := range units {
		if u.Plugin == nil {
			report(false, "load "+u.ID, "%s", u.Err)
			continue
		}
		checkSource(u.Plugin, *q, *verbose, *noAudio, *noCovers, strings.Split(*qualityList, ","))
	}
	fmt.Printf("# %s: %d failed\n", pack.Header.ID, fails)
	os.Exit(fails)
}

// sourceIDs is the ids of the sources of pack, for the message of an unknown -source.
func sourceIDs(pack *plugin.Pack) string {
	ids := make([]string, len(pack.Units))
	for i, u := range pack.Units {
		ids[i] = u.ID
	}
	return strings.Join(ids, ", ")
}

// checkSource exercises every capability one source exports, the way OpenTone calls it.
func checkSource(p *plugin.Plugin, q string, verbose, noAudio, noCovers bool, qualities []string) {
	a := plugin.NewProvider(p)
	caps := a.Caps()
	report(true, "load", "%s %s (%s) hosts=%v caps=%+v", p.ID, p.Version, p.Name, p.Hosts, caps)

	covers := func(name string, list []string) {
		if !noCovers {
			checkCovers(name, list, fetchCover)
		}
	}
	var sample []model.Song
	if caps.Search {
		for page := 1; page <= 2; page++ {
			t0 := time.Now()
			songs, more, err := a.Search(context.Background(), q, page, 30)
			name := fmt.Sprintf("search p%d", page)
			if err != nil {
				report(false, name, "%v (%v)", describe(err), time.Since(t0).Round(time.Millisecond))
				break
			}
			report(len(songs) > 0 || page > 1, name, "%d songs, hasMore=%v, %v; %s", len(songs), more, time.Since(t0).Round(time.Millisecond), songLine(songs, 3))
			if page == 1 {
				sample = songs
				covers("search", songCovers(songs))
			}
			if !more {
				break
			}
		}
	}
	checkPlay := func(label string, songs []model.Song) {
		if !caps.URL {
			return
		}
		s, ok := firstPlayable(songs)
		if !ok {
			if len(songs) == 0 {
				skip(label, "no song")
				return
			}
			// every song is marked unplayable (e.g. previews only): url() must still answer for it
			s = songs[0]
			label += " (unplayable song)"
		}
		for _, quality := range qualities {
			quality = strings.TrimSpace(quality)
			name := label
			if quality != "" {
				name += " (" + quality + ")"
			}
			t0 := time.Now()
			ur, err := a.URLWithQuality(&s, quality)
			if err != nil {
				report(quality != "" && plugin.CodeOf(err) != plugin.CodeScript && plugin.CodeOf(err) != plugin.CodeBadResult, name, "%s: %v", s.Name, describe(err))
				continue
			}
			detail := ""
			if !noAudio {
				detail, err = probeAudio(a, ur)
				if err != nil {
					report(false, name, "%s: url ok but audio fetch failed: %v", s.Name, err)
					continue
				}
			}
			report(true, name, "%s → %s ext=%s preview=%v %s (%v)", s.Name, short(ur.URL), ur.Ext, ur.Preview, detail, time.Since(t0).Round(time.Millisecond))
		}
	}
	checkPlay("url", sample)
	if caps.Lyrics && len(sample) > 0 {
		s := sample[0]
		l, err := a.Lyrics(&s)
		switch {
		case plugin.CodeOf(err) == plugin.CodeNotFound:
			skip("lyrics", s.Name+": not_found (this song has none)")
		case err != nil:
			report(false, "lyrics", "%s: %v", s.Name, describe(err))
		case l == "":
			skip("lyrics", s.Name+": empty (OpenTone looks for lyrics on other platforms)")
		default:
			timed := regexp.MustCompile(`\[\d+:\d+`).MatchString(l)
			report(true, "lyrics", "%s: %d chars, timed=%v, %q", s.Name, len(l), timed, firstLine(l))
		}
	}
	if caps.Toplist {
		lists, err := a.Toplists()
		if err != nil || len(lists) == 0 {
			report(false, "toplists", "%d lists, %v", len(lists), describe(err))
		} else {
			report(true, "toplists", "%d lists, first %q (%s)", len(lists), lists[0].Name, lists[0].ID)
			songs, err := a.ToplistSongs(lists[0].ID)
			report(err == nil && len(songs) > 0, "toplistSongs", "%d songs %v; %s", len(songs), describe(err), songLine(songs, 2))
			covers("toplistSongs", songCovers(songs))
			checkPlay("url (toplist)", songs)
		}
	}
	firstSongs := func(name string, lists []provider.Playlist, err error) {
		if err != nil || len(lists) == 0 {
			report(false, name, "%d lists, %v", len(lists), describe(err))
			return
		}
		report(true, name, "%d lists, first %q (%s)", len(lists), lists[0].Name, lists[0].ID)
		covers(name, listCovers(lists))
		songs, err := a.PlaylistSongs(lists[0].ID)
		report(err == nil && len(songs) > 0, name+" → songs", "%d songs %v; %s", len(songs), describe(err), songLine(songs, 2))
		covers(name+" → songs", songCovers(songs))
	}
	if caps.Playlist {
		if p.Exports["recommendPlaylists"] {
			l, err := a.RecommendPlaylists()
			firstSongs("recommendPlaylists", l, err)
		}
	}
	if caps.PlaylistSearch {
		l, err := a.SearchPlaylists(q)
		firstSongs("searchPlaylists", l, err)
	}
	if caps.PlaylistCategory {
		cats, err := a.PlaylistCategories()
		if err != nil || len(cats) == 0 {
			report(false, "playlistCategories", "%d, %v", len(cats), describe(err))
		} else {
			report(true, "playlistCategories", "%d categories, e.g. %q", len(cats), cats[len(cats)/2].Name)
			c := cats[0]
			for _, x := range cats {
				if x.ID != "" {
					c = x
					break
				}
			}
			l, err := a.CategoryPlaylists(c.ID, 1)
			report(err == nil && len(l) > 0, "categoryPlaylists", "%q → %d lists %v", c.Name, len(l), describe(err))
			if err == nil && len(l) > 0 && caps.Playlist {
				songs, err := a.PlaylistSongs(l[0].ID)
				report(err == nil && len(songs) > 0, "categoryPlaylists → songs", "%q: %d songs %v; %s", l[0].Name, len(songs), describe(err), songLine(songs, 2))
			}
		}
	}
	if caps.Album {
		albums, err := a.SearchAlbums(q)
		if err != nil || len(albums) == 0 {
			report(false, "searchAlbums", "%d, %v", len(albums), describe(err))
		} else {
			report(true, "searchAlbums", "%d albums, first %q (%s)", len(albums), albums[0].Name, albums[0].ID)
			covers("searchAlbums", listCovers(albums))
			songs, err := a.AlbumSongs(albums[0].ID)
			report(err == nil && len(songs) > 0, "albumSongs", "%d songs %v; %s", len(songs), describe(err), songLine(songs, 2))
			covers("albumSongs", songCovers(songs))
		}
	}
}

func describe(err error) string {
	if err == nil {
		return ""
	}
	var pe *plugin.Error
	if errors.As(err, &pe) {
		return pe.Code + ": " + pe.Detail
	}
	return err.Error()
}

func firstPlayable(songs []model.Song) (model.Song, bool) {
	for _, s := range songs {
		if s.Extra["playable"] != "false" {
			return s, true
		}
	}
	return model.Song{}, false
}

func songLine(songs []model.Song, n int) string {
	var parts []string
	for i, s := range songs {
		if i >= n {
			break
		}
		flags := ""
		if s.Extra["playable"] == "false" {
			flags += " ✗"
		}
		if s.Extra["vip"] == "true" {
			flags += " vip"
		}
		parts = append(parts, fmt.Sprintf("%s — %s [%ds%s]", s.Name, s.Artist, s.Duration, flags))
	}
	return strings.Join(parts, " | ")
}

func short(u string) string {
	if len(u) > 90 {
		return u[:90] + "…"
	}
	return u
}

func firstLine(s string) string {
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" && !strings.HasPrefix(l, "[ti:") && !strings.HasPrefix(l, "[ar:") {
			if len(l) > 60 {
				l = l[:60]
			}
			return l
		}
	}
	return ""
}

// probeAudio fetches the first 64 KB the way playback does and names the container it sees.
func probeAudio(a *plugin.Provider, ur *provider.URLResult) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ur.URL, nil)
	if err != nil {
		return "", err
	}
	for k, v := range provider.FetchHeaders(a, ur) {
		req.Header.Set(k, v)
	}
	req.Header.Set("Range", "bytes=0-65535")
	resp, err := provider.FetchClient(a, nil).Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	head, _ := io.ReadAll(io.LimitReader(resp.Body, 64))
	kind := "unknown"
	switch {
	case len(head) >= 3 && string(head[:3]) == "ID3", len(head) >= 2 && head[0] == 0xFF && head[1]&0xE0 == 0xE0:
		kind = "mp3"
	case len(head) >= 4 && string(head[:4]) == "fLaC":
		kind = "flac"
	case len(head) >= 8 && string(head[4:8]) == "ftyp":
		kind = "mp4/m4a"
	case len(head) >= 4 && string(head[:4]) == "OggS":
		kind = "ogg"
	case len(head) >= 4 && string(head[:4]) == "RIFF":
		kind = "wav"
	case len(head) >= 4 && head[0] == 0x1A && head[1] == 0x45:
		kind = "webm"
	}
	if kind == "unknown" {
		return fmt.Sprintf("HTTP %d %s head=%s", resp.StatusCode, resp.Header.Get("Content-Type"), hex.EncodeToString(head[:min(8, len(head))])), errors.New("not audio")
	}
	return fmt.Sprintf("HTTP %d %s (%s)", resp.StatusCode, kind, resp.Header.Get("Content-Type")), nil
}
