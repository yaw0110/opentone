package plugin

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yaw0110/opentone/sidecar/internal/model"

	"github.com/yaw0110/opentone/sidecar/internal/netguard"
)

func src(header map[string]string, body string) string {
	h := map[string]string{"id": "demo", "name": "示例", "version": "1.0.0", "api": "1"}
	for k, v := range header {
		h[k] = v
	}
	var b strings.Builder
	b.WriteString("// ==OpenTonePlugin==\n")
	for _, k := range []string{"id", "name", "version", "api", "author", "homepage", "description", "hosts", "updateURL", "downloadURL"} {
		if v, ok := h[k]; ok && v != "-" {
			b.WriteString("// @" + k + " " + v + "\n")
		}
	}
	b.WriteString("// ==/OpenTonePlugin==\n")
	b.WriteString(body)
	return b.String()
}

type memKV struct {
	mu sync.Mutex
	m  map[string]kvEntry
}

type kvEntry struct {
	v   string
	exp time.Time
}

func newMemKV() *memKV { return &memKV{m: map[string]kvEntry{}} }

func (k *memKV) Get(key string) (string, bool, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	e, ok := k.m[key]
	if !ok || (!e.exp.IsZero() && time.Now().After(e.exp)) {
		return "", false, nil
	}
	return e.v, true, nil
}
func (k *memKV) Set(key, v string, exp time.Time) error {
	k.mu.Lock()
	k.m[key] = kvEntry{v, exp}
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
	for key, e := range k.m {
		if strings.HasPrefix(key, prefix) {
			n += len(key) + len(e.v)
		}
	}
	return n, nil
}

type logLine struct{ id, level, msg string }

type testEnv struct {
	Env
	mu    sync.Mutex
	lines []logLine
	sets  map[string]string
}

func newEnv() *testEnv {
	e := &testEnv{sets: map[string]string{}}
	e.KV = newMemKV()
	e.AppVersion = "0.7.0-test"
	e.Log = func(id, level, msg string) {
		e.mu.Lock()
		e.lines = append(e.lines, logLine{id, level, msg})
		e.mu.Unlock()
	}
	e.Setting = func(id, key string) (string, bool) {
		e.mu.Lock()
		defer e.mu.Unlock()
		v, ok := e.sets[id+"."+key]
		return v, ok
	}
	return e
}

func (e *testEnv) logs() []logLine {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]logLine(nil), e.lines...)
}

// upstream starts a fake server and returns a client that sends every host to it, through the
// real guarded dialer (so loopback is refused unless netguard allows it).
func upstream(t *testing.T, h http.Handler) (*httptest.Server, *http.Client) {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	tr := netguard.Transport()
	dial := tr.DialContext
	addr := srv.Listener.Addr().String()
	tr.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return dial(ctx, network, addr)
	}
	return srv, &http.Client{Transport: tr}
}

// upstreamTLS is upstream for https URLs (the test certificate is trusted by the returned client).
func upstreamTLS(t *testing.T, h http.Handler) *http.Client {
	t.Helper()
	srv := httptest.NewTLSServer(h)
	t.Cleanup(srv.Close)
	tr := netguard.Transport()
	tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
	dial := tr.DialContext
	addr := srv.Listener.Addr().String()
	tr.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return dial(ctx, network, addr)
	}
	return &http.Client{Transport: tr}
}

func mustLoad(t *testing.T, s string, env Env) *Plugin {
	t.Helper()
	p, err := Load(s, env)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	t.Cleanup(p.Close)
	return p
}

func shrink(t *testing.T, ptr *time.Duration, d time.Duration) {
	old := *ptr
	*ptr = d
	t.Cleanup(func() { *ptr = old })
}

func allowLoopback(t *testing.T) {
	netguard.SetAllowLoopback(true)
	t.Cleanup(func() { netguard.SetAllowLoopback(false) })
}

func songWithID(id string) model.Song { return model.Song{ID: id, Name: id, Source: "demo"} }
