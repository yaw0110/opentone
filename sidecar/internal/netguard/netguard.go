// Package netguard keeps requests made on behalf of untrusted code (音源插件) and of
// untrusted URLs (插件给的播放地址、封面) off this machine and the local network.
//
// The check runs on the address actually dialed (net.Dialer.Control), so a name that
// resolves to a public address at check time and a private one at connect time
// (DNS rebinding) is still refused. Guarded clients never use a proxy: with a proxy
// the dialed address would be the proxy's, not the target's.
package netguard

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"sync/atomic"
	"syscall"
	"time"
)

// ErrBlocked is wrapped by every refusal, so callers can tell "not allowed" from a network failure.
var ErrBlocked = errors.New("blocked address")

var allowLoopback atomic.Bool

// SetAllowLoopback lets guarded clients reach 127.0.0.0/8 and ::1. Only tests and the
// hidden sidecar flag --plugin-allow-loopback use it (fake upstreams run on loopback).
func SetAllowLoopback(v bool) { allowLoopback.Store(v) }

// AllowLoopback reports the current setting.
func AllowLoopback() bool { return allowLoopback.Load() }

var (
	nat64 = netip.MustParsePrefix("64:ff9b::/96")
	// RFC 2544 benchmarking range, widely used by TUN VPN clients (Clash, Mihomo, sing-box, Surge)
	// as a Fake-IP DNS pool (D-61). Allowed only when resolved from a hostname, never as a literal IP.
	fakeIP = netip.MustParsePrefix("198.18.0.0/15")
)

var blockedPrefixes = func() []netip.Prefix {
	var out []netip.Prefix
	for _, s := range []string{
		"0.0.0.0/8",      // "this network"
		"100.64.0.0/10",  // carrier-grade NAT
		"192.0.0.0/24",   // IETF protocol assignments
		"240.0.0.0/4",    // reserved
		"64:ff9b:1::/48", // local-use NAT64
		"fec0::/10",      // deprecated site-local
		"2001:db8::/32",  // documentation
	} {
		out = append(out, netip.MustParsePrefix(s))
	}
	return out
}()

// CheckAddr refuses loopback (unless allowed), private, link-local, multicast,
// unspecified and other non-public addresses (including 198.18.0.0/15).
func CheckAddr(a netip.Addr) error { return checkAddr(a, false) }

func checkAddr(a netip.Addr, allowFakeIP bool) error {
	a = a.Unmap()
	// Well-known NAT64 (DNS64 networks) carries the IPv4 address in the last 32 bits: judge that one.
	if a.Is6() && nat64.Contains(a) {
		b := a.As16()
		return checkAddr(netip.AddrFrom4([4]byte{b[12], b[13], b[14], b[15]}), allowFakeIP)
	}
	if !a.IsValid() {
		return fmt.Errorf("%w: invalid", ErrBlocked)
	}
	if a.IsLoopback() {
		if allowLoopback.Load() {
			return nil
		}
		return fmt.Errorf("%w: %s is loopback", ErrBlocked, a)
	}
	if a.IsPrivate() || a.IsLinkLocalUnicast() || a.IsLinkLocalMulticast() || a.IsInterfaceLocalMulticast() ||
		a.IsMulticast() || a.IsUnspecified() {
		return fmt.Errorf("%w: %s is not a public address", ErrBlocked, a)
	}
	if !allowFakeIP && fakeIP.Contains(a) {
		return fmt.Errorf("%w: %s is not a public address", ErrBlocked, a)
	}
	for _, p := range blockedPrefixes {
		if p.Contains(a) {
			return fmt.Errorf("%w: %s is not a public address", ErrBlocked, a)
		}
	}
	return nil
}

// CheckHost resolves host (or parses an IP literal) and requires every address to be public
// (names resolved to a VPN Fake-IP in 198.18.0.0/15 pass; literal 198.18.x.x is refused).
func CheckHost(ctx context.Context, host string) error {
	if a, err := netip.ParseAddr(host); err == nil {
		return checkAddr(a, false)
	}
	addrs, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return err
	}
	if len(addrs) == 0 {
		return fmt.Errorf("no address for %s", host)
	}
	for _, a := range addrs {
		if err := checkAddr(a, true); err != nil {
			return err
		}
	}
	return nil
}

func dialControl(_, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrBlocked, err)
	}
	a, err := netip.ParseAddr(host)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrBlocked, err)
	}
	return checkAddr(a, true)
}

// Transport returns a transport that refuses non-public destinations at connect time and uses no proxy.
// Literal 198.18.0.0/15 addresses are refused before dialing; hostnames resolving to 198.18.0.0/15
// (TUN Fake-IP VPNs) are allowed while private/loopback/CGNAT/link-local addresses stay blocked.
func Transport() *http.Transport {
	d := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second, Control: dialControl}
	return &http.Transport{
		Proxy: nil,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if host, _, err := net.SplitHostPort(addr); err == nil {
				if a, err := netip.ParseAddr(host); err == nil {
					if err := checkAddr(a, false); err != nil {
						return nil, err
					}
				}
			}
			return d.DialContext(ctx, network, addr)
		},
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          32,
		IdleConnTimeout:       60 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: time.Second,
	}
}

var shared = Transport()

// Client is a guarded client. timeout 0 bounds only connect, TLS and response headers
// (for audio bodies of any length); cancel those through the request context.
func Client(timeout time.Duration) *http.Client {
	if timeout > 0 {
		return &http.Client{Transport: shared, Timeout: timeout}
	}
	return streamClient
}

var streamClient = func() *http.Client {
	t := Transport()
	t.ResponseHeaderTimeout = 20 * time.Second
	return &http.Client{Transport: t}
}()

// IsBlocked reports whether err (possibly wrapped by net/http) is a guard refusal.
func IsBlocked(err error) bool { return errors.Is(err, ErrBlocked) }
