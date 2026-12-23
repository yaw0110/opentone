package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/yaw0110/opentone/sidecar/internal/model"
	"github.com/yaw0110/opentone/sidecar/internal/netguard"
	"github.com/yaw0110/opentone/sidecar/internal/provider"
)

// What a list of covers must meet: a missing or oversized cover raises no error anywhere, so without
// this check nobody notices (D-60).
const (
	coverSample   = 10        // images fetched per list
	minCoverShare = 0.8       // of the rows have a cover, and of the sampled covers load
	maxCoverAvg   = 300 << 10 // bytes; a 500 px JPEG is 30–110 KB
	coverMaxBytes = 5 << 20   // the app's own limit (internal/api/cover.go)
)

func songCovers(songs []model.Song) []string {
	out := make([]string, len(songs))
	for i, s := range songs {
		out[i] = s.Cover
	}
	return out
}

func listCovers(lists []provider.Playlist) []string {
	out := make([]string, len(lists))
	for i, l := range lists {
		out[i] = l.Cover
	}
	return out
}

// checkCovers reports whether enough of a list's rows (one entry each, "" = none) have a cover that
// loads and is thumbnail-sized.
func checkCovers(name string, covers []string, get func(string) (int, error)) {
	if len(covers) == 0 {
		return // the list itself is already reported
	}
	ok, detail := judgeCovers(covers, get)
	report(ok, "covers ("+name+")", "%s", detail)
}

func judgeCovers(covers []string, get func(string) (int, error)) (bool, string) {
	var have []string
	for _, c := range covers {
		if c != "" {
			have = append(have, c)
		}
	}
	detail := fmt.Sprintf("%d/%d rows have one", len(have), len(covers))
	if len(have) == 0 {
		return false, detail
	}
	n := min(coverSample, len(have))
	sizes, errs := make([]int, n), make([]error, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() { sizes[i], errs[i] = get(have[i*len(have)/n]) }) // spread over the list
	}
	wg.Wait()
	loaded, total := 0, 0
	var firstErr error
	for i := range n {
		if errs[i] == nil {
			loaded++
			total += sizes[i]
		} else if firstErr == nil {
			firstErr = errs[i]
		}
	}
	avg := total / max(1, loaded)
	detail += fmt.Sprintf("; %d/%d sampled load, avg %d KB", loaded, n, avg>>10)
	if firstErr != nil {
		detail += fmt.Sprintf(" (%v)", firstErr)
	}
	ok := float64(len(have)) >= minCoverShare*float64(len(covers)) && float64(loaded) >= minCoverShare*float64(n)
	if avg > maxCoverAvg {
		ok = false
		detail += "; too big, ask the platform for a thumbnail (about 500 px)"
	}
	return ok, detail
}

var coverClient = netguard.Client(15 * time.Second)

// fetchCover returns the size of the image at u. Some hosts hang now and then, so it asks twice.
func fetchCover(u string) (int, error) {
	n, err := fetchCoverOnce(u)
	if err != nil && !errors.Is(err, errCover) {
		n, err = fetchCoverOnce(u)
	}
	return n, err
}

var errCover = errors.New("bad cover")

func fetchCoverOnce(u string) (int, error) {
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, u, nil)
	if err != nil {
		return 0, fmt.Errorf("%w: %v", errCover, err)
	}
	req.Header.Set("User-Agent", "Mozilla/5.0")
	resp, err := coverClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, coverMaxBytes+1))
	if err != nil {
		return 0, err
	}
	// An <img> goes by the bytes when the host labels a picture as something else.
	ct := resp.Header.Get("Content-Type")
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(ct, "image/") && !strings.HasPrefix(http.DetectContentType(body), "image/") {
		return 0, fmt.Errorf("%w: HTTP %d %s %s", errCover, resp.StatusCode, ct, short(u))
	}
	if len(body) > coverMaxBytes {
		return 0, fmt.Errorf("%w: over 5 MB %s", errCover, short(u))
	}
	return len(body), nil
}
