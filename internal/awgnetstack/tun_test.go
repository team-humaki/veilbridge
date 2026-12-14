package awgnetstack

import (
	"context"
	"io"
	"net/netip"
	"testing"
	"time"

	"gvisor.dev/gvisor/pkg/tcpip"
	"gvisor.dev/gvisor/pkg/tcpip/network/ipv4"
	"gvisor.dev/gvisor/pkg/tcpip/network/ipv6"
)

// The local addresses go into the stack whole: /32 for IPv4, /128 for IPv6,
// and an IPv4-mapped address stays an IPv6 one. This is the line patched for
// the newer gVisor address types; a shorter prefix would make the stack also
// take the subnet's broadcast address (e.g. 192.0.2.255) as its own.
func TestLocalAddressesKeepFullPrefix(t *testing.T) {
	want := map[netip.Prefix]tcpip.NetworkProtocolNumber{
		netip.MustParsePrefix("192.0.2.10/32"):         ipv4.ProtocolNumber,
		netip.MustParsePrefix("2001:db8::10/128"):      ipv6.ProtocolNumber,
		netip.MustParsePrefix("::ffff:192.0.2.11/128"): ipv6.ProtocolNumber,
	}
	var local []netip.Addr
	for p := range want {
		local = append(local, p.Addr())
	}
	dev, tnet, err := CreateNetTUN(local, nil, 1420)
	if err != nil {
		t.Fatalf("CreateNetTUN: %v", err)
	}
	defer dev.Close()

	got := map[netip.Prefix]tcpip.NetworkProtocolNumber{}
	for _, pa := range tnet.stack.AllAddresses()[1] {
		got[pa.AddressWithPrefix] = pa.Protocol
	}
	for p, proto := range want {
		if g, ok := got[p]; !ok {
			t.Errorf("address %v is not on the stack; it has %v", p, got)
		} else if g != proto {
			t.Errorf("address %v has protocol %d, want %d", p, g, proto)
		}
	}
}

// A connection between two sockets of the stack works over IPv4 and IPv6, so
// the local addresses are ones the stack really answers on. Both ends are in
// the stack (HandleLocal): no packet goes through the device's Read or Write.
func TestTCPThroughStack(t *testing.T) {
	local := []netip.Addr{netip.MustParseAddr("192.0.2.10"), netip.MustParseAddr("2001:db8::10")}
	dev, tnet, err := CreateNetTUN(local, nil, 1420)
	if err != nil {
		t.Fatalf("CreateNetTUN: %v", err)
	}
	defer dev.Close()

	for _, a := range local {
		ap := netip.AddrPortFrom(a, 8080)
		ln, err := tnet.ListenTCPAddrPort(ap)
		if err != nil {
			t.Fatalf("listen %v: %v", ap, err)
		}
		defer ln.Close()
		go func() {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_, _ = c.Write([]byte("hi"))
			_ = c.Close()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		conn, err := tnet.DialContextTCPAddrPort(ctx, ap)
		cancel()
		if err != nil {
			t.Fatalf("dial %v: %v", ap, err)
		}
		_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
		b, err := io.ReadAll(conn)
		if err != nil || string(b) != "hi" {
			t.Errorf("read from %v: %q, %v; want \"hi\"", ap, b, err)
		}
		_ = conn.Close()
	}
}
