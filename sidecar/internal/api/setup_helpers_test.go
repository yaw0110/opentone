package api

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yaw0110/opentone/sidecar/internal/netguard"
)

// The tests of a link that leads to a zip, a manifest or a plugin share one fake "plugins.example.com":
// every name is dialed at one https test server on this machine (netguard allows loopback, the test
// certificate is trusted), and the server answers from a table by path.
type fakeLinks struct {
	mu       sync.Mutex
	files    map[string]string // path -> body
	status   map[string]int    // path -> status (default 200)
	parallel int32             // how many requests are being answered now
	peak     int32
}

var links = &fakeLinks{}

func resetLinks() {
	links.mu.Lock()
	defer links.mu.Unlock()
	links.files, links.status = map[string]string{}, map[string]int{}
	atomic.StoreInt32(&links.parallel, 0)
	atomic.StoreInt32(&links.peak, 0)
}

func (f *fakeLinks) serve(w http.ResponseWriter, r *http.Request) {
	n := atomic.AddInt32(&f.parallel, 1)
	defer atomic.AddInt32(&f.parallel, -1)
	for {
		old := atomic.LoadInt32(&f.peak)
		if n <= old || atomic.CompareAndSwapInt32(&f.peak, old, n) {
			break
		}
	}
	time.Sleep(time.Millisecond) // a request in flight is seen by a test that measured the peak
	f.mu.Lock()
	body, ok := f.files[r.URL.Path]
	status, hasStatus := f.status[r.URL.Path]
	f.mu.Unlock()
	if !ok {
		http.NotFound(w, r)
		return
	}
	if hasStatus {
		w.WriteHeader(status)
	}
	_, _ = w.Write([]byte(body))
}

func peakParallel() int32 { return atomic.LoadInt32(&links.peak) }

// serveFile makes path answer with body on every fake name.
func serveFile(t *testing.T, path, body string, status int) {
	t.Helper()
	links.mu.Lock()
	defer links.mu.Unlock()
	links.files[path] = body
	links.status[path] = status
}

// loopbackTLS starts the https server and returns it with a client that dials every host at it: the
// fetcher's own rules (https, redirects, netguard) still apply. It belongs to t (its cleanups close it,
// so a parent test that serves files in t.Run sub-tests calls it inside each of them); every call
// starts over with no files served, so serve them after the call.
func loopbackTLS(t *testing.T) (*httptest.Server, *http.Client) {
	t.Helper()
	resetLinks()
	srv := httptest.NewTLSServer(http.HandlerFunc(links.serve))
	t.Cleanup(srv.Close)
	tr := netguard.Transport()
	tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
	dial := tr.DialContext
	addr := srv.Listener.Addr().String()
	tr.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) { return dial(ctx, network, addr) }
	return srv, &http.Client{Transport: tr}
}

func repeat(s string, n int) string { return strings.Repeat(s, n) }

func contains(s, sub string) bool { return strings.Contains(s, sub) }
