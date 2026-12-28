package netguard

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"
)

func TestCheckAddr(t *testing.T) {
	SetAllowLoopback(false)
	bad := []string{"127.0.0.1", "::1", "10.1.2.3", "172.16.0.1", "192.168.1.1", "169.254.169.254",
		"fe80::1", "fc00::1", "224.0.0.1", "0.0.0.0", "::", "100.64.1.1", "::ffff:127.0.0.1", "::ffff:10.0.0.1",
		"64:ff9b::a00:1" /* NAT64 of 10.0.0.1 */, "64:ff9b::7f00:1", "fec0::1"}
	for _, s := range bad {
		if CheckAddr(netip.MustParseAddr(s)) == nil {
			t.Errorf("%s should be blocked", s)
		}
	}
	for _, s := range []string{"1.1.1.1", "8.8.8.8", "2606:4700:4700::1111", "64:ff9b::101:101" /* NAT64 of 1.1.1.1 */} {
		if err := CheckAddr(netip.MustParseAddr(s)); err != nil {
			t.Errorf("%s should pass: %v", s, err)
		}
	}
	SetAllowLoopback(true)
	defer SetAllowLoopback(false)
	if err := CheckAddr(netip.MustParseAddr("127.0.0.1")); err != nil {
		t.Errorf("loopback allowed: %v", err)
	}
	if CheckAddr(netip.MustParseAddr("192.168.1.1")) == nil {
		t.Error("private stays blocked when loopback is allowed")
	}
}

func TestClientRefusesLoopbackAtDial(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) }))
	defer srv.Close()
	SetAllowLoopback(false)
	_, err := Client(2 * time.Second).Get(srv.URL)
	if err == nil || !IsBlocked(err) {
		t.Fatalf("want blocked, got %v", err)
	}
	// a name that resolves to loopback is refused too
	if _, err := Client(2 * time.Second).Get("http://localhost:" + srv.Listener.Addr().(interface{ String() string }).String()[len("127.0.0.1:"):]); err == nil {
		t.Fatal("localhost should be refused")
	}
	SetAllowLoopback(true)
	defer SetAllowLoopback(false)
	resp, err := Client(2 * time.Second).Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
}

func TestCheckHostLiteral(t *testing.T) {
	SetAllowLoopback(false)
	for _, ip := range []string{"127.0.0.1", "198.18.0.100"} {
		if CheckHost(context.Background(), ip) == nil {
			t.Fatalf("literal %s must fail", ip)
		}
	}
}

func TestFakeIPAllowedForHostnameOnly(t *testing.T) {
	SetAllowLoopback(false)
	a := netip.MustParseAddr("198.18.0.100")
	if CheckAddr(a) == nil {
		t.Fatal("CheckAddr must still block literal 198.18.0.100")
	}
	if err := checkAddr(a, true); err != nil {
		t.Fatalf("resolved Fake-IP 198.18.0.100 should pass: %v", err)
	}
	if err := checkAddr(netip.MustParseAddr("64:ff9b::c612:64"), true); err != nil {
		t.Fatalf("NAT64 of Fake-IP should pass when allowFakeIP=true: %v", err)
	}
	if checkAddr(netip.MustParseAddr("192.168.1.1"), true) == nil {
		t.Fatal("private IP must stay blocked even when allowFakeIP=true")
	}
	if _, err := Client(2 * time.Second).Get("http://198.18.0.1/"); err == nil || !IsBlocked(err) {
		t.Fatalf("literal 198.18.0.1 dial must be blocked, got %v", err)
	}
}
