package plugin

import (
	"net/url"
	"testing"

	"github.com/yaw0110/opentone/sidecar/internal/netguard"
)

func TestLinkAllowed(t *testing.T) {
	cases := []struct {
		raw      string
		loopback bool // the hidden test flag
		want     bool
	}{
		{"https://example.com/a.js", false, true},
		{"https://user:pw@example.com/a.js", false, false},
		{"http://example.com/a.js", false, false},
		{"http://example.com/a.js", true, false}, // http is never fine to another host
		{"http://127.0.0.1:8080/a.js", false, false},
		{"http://127.0.0.1:8080/a.js", true, true},
		{"http://localhost/a.js", true, true},
		{"http://192.168.1.5/a.js", true, false},
		{"ftp://example.com/a.js", true, false},
		{"https:///a.js", false, false},
	}
	for _, c := range cases {
		netguard.SetAllowLoopback(c.loopback)
		u, _ := url.Parse(c.raw)
		if got := LinkAllowed(u); got != c.want {
			t.Errorf("%s (loopback flag %v): %v, want %v", c.raw, c.loopback, got, c.want)
		}
	}
	netguard.SetAllowLoopback(false)
	if LinkAllowed(nil) {
		t.Error("nil is allowed")
	}
}
