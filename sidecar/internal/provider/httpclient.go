package provider

import (
	"net/http"
	"time"

	"github.com/yaw0110/opentone/sidecar/internal/netguard"
)

// StreamClient is for audio bodies of unbounded length: it bounds dialing, TLS and
// waiting for response headers, but not the body. Cancel via the request context.
var StreamClient = func() *http.Client {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.ResponseHeaderTimeout = 20 * time.Second
	return &http.Client{Transport: t}
}()

// FetchClient is the client for fetching p's audio, covers and redirects: 音源插件 get the
// guarded client (no loopback / LAN, no proxy, see internal/netguard); everyone else gets fallback.
func FetchClient(p Provider, fallback *http.Client) *http.Client {
	if fc, ok := p.(interface{ FetchClient() *http.Client }); ok {
		return fc.FetchClient() // a plugin: guarded, redirects held to its @hosts
	}
	if p != nil && IsPlugin(p) {
		return netguard.Client(0)
	}
	return fallback
}
