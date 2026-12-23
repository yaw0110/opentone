package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/yaw0110/opentone/sidecar/internal/netguard"
)

const (
	maxCoverBytes            = 5 << 20
	maxCoverCacheBytes int64 = 200 << 20
	coverTimeout             = 10 * time.Second
)

// coverHedge: an image host that has not answered by then gets another request while the first keeps
// running (some hosts hang on part of the connections and answer the rest at once).
var coverHedge = []time.Duration{0, 1200 * time.Millisecond, 3 * time.Second}

// coverClient refuses loopback / LAN addresses (internal/netguard): cover URLs come from platforms
// and 音源插件, never from this machine.
var coverClient = netguard.Client(coverTimeout)

var errNotCover = errors.New("not an image")

// handleCover re-serves a remote cover image from the sidecar origin: for http covers the webview may
// not load itself, and for hosts it cannot reach or that hang. Images are kept in <data>/cover-cache.
func (s *Server) handleCover(w http.ResponseWriter, r *http.Request) {
	u, err := url.Parse(r.URL.Query().Get("u"))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		http.Error(w, "bad url", http.StatusBadRequest)
		return
	}
	sum := sha256.Sum256([]byte(u.String()))
	key := hex.EncodeToString(sum[:16])
	// Not the request's context: a row scrolled away still fills the cache for the next time.
	path, err := s.coverCache.Ensure(key, s.coverCache.Path("cover", key, "bin"), func() error {
		ct, body, err := fetchCover(context.Background(), u.String())
		if err != nil {
			return err
		}
		dst := s.coverCache.Path("cover", key, "bin")
		if err := os.WriteFile(dst+".part", append([]byte(ct+"\n"), body...), 0o600); err != nil {
			return err
		}
		return os.Rename(dst+".part", dst)
	})
	if err != nil {
		http.Error(w, "fetch failed", http.StatusBadGateway)
		return
	}
	raw, err := os.ReadFile(path)
	ct, body, ok := bytes.Cut(raw, []byte("\n")) // the file is the content type, a newline, the image
	if err != nil || !ok {
		http.Error(w, "fetch failed", http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", string(ct))
	w.Header().Set("Cache-Control", "private, max-age=86400")
	_, _ = w.Write(body)
}

// fetchCover returns the first good answer among the requests coverHedge starts. A failed request
// starts the next one right away; an answer that is not an image ends it (asking again won't help).
func fetchCover(ctx context.Context, u string) (string, []byte, error) {
	ctx, cancel := context.WithTimeout(ctx, coverTimeout)
	defer cancel()
	type result struct {
		ct   string
		body []byte
		err  error
	}
	results := make(chan result, len(coverHedge))
	started, failed := 0, 0
	start := func() {
		started++
		go func() {
			ct, body, err := getCover(ctx, u)
			results <- result{ct, body, err}
		}()
	}
	start()
	begin := time.Now()
	for {
		var next <-chan time.Time
		if started < len(coverHedge) {
			next = time.After(time.Until(begin.Add(coverHedge[started])))
		}
		select {
		case <-next:
			start()
		case res := <-results:
			if res.err == nil || errors.Is(res.err, errNotCover) || netguard.IsBlocked(res.err) {
				return res.ct, res.body, res.err
			}
			if failed++; failed == len(coverHedge) {
				return "", nil, res.err
			}
			if failed == started {
				start()
			}
		case <-ctx.Done():
			return "", nil, ctx.Err()
		}
	}
}

func getCover(ctx context.Context, u string) (string, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return "", nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0")
	resp, err := coverClient.Do(req)
	if err != nil {
		return "", nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 500 {
		return "", nil, errors.New(resp.Status)
	}
	ct := resp.Header.Get("Content-Type")
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(ct, "image/") || resp.ContentLength > maxCoverBytes {
		return "", nil, errNotCover
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxCoverBytes+1))
	if err != nil {
		return "", nil, err
	}
	if len(body) == 0 || len(body) > maxCoverBytes {
		return "", nil, errNotCover
	}
	return ct, body, nil
}
