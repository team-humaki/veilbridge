//go:build linux

package openwrt

import (
	"encoding/binary"
	"errors"
	"net"
	"net/netip"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

// The netlink lookup against the real kernel of the machine running the
// tests: the loopback address leaves by lo, and an outside address by the
// interface of the default route, marked or not (no rules route the mark
// here).
func TestLookupRouteOnTheKernel(t *testing.T) {
	lo, err := net.InterfaceByName("lo")
	if err != nil {
		t.Skip("no lo")
	}
	idx, err := lookupRoute(routeQuery{dst: netip.MustParseAddr("127.0.0.1")})
	if err != nil || idx != lo.Index {
		t.Fatalf("127.0.0.1: %d %v, want lo (%d)", idx, err, lo.Index)
	}
	plain, err := lookupRoute(routeQuery{dst: netip.MustParseAddr("192.0.2.1")})
	if err != nil {
		t.Skipf("no route to 192.0.2.1 on this machine: %v", err)
	}
	marked, err := lookupRoute(routeQuery{dst: netip.MustParseAddr("192.0.2.1"), mark: tunnelMarkValue})
	if err != nil || marked != plain || plain == 0 {
		t.Errorf("plain %d, marked %d %v", plain, marked, err)
	}
}

// attrs reads a request's route attributes back.
func attrs(t *testing.T, req []byte) (unix.RtMsg, map[uint16][]byte) {
	t.Helper()
	msgs, err := syscall.ParseNetlinkMessage(req)
	if err != nil || len(msgs) != 1 || msgs[0].Header.Type != unix.RTM_GETROUTE {
		t.Fatalf("request %v %v", msgs, err)
	}
	var rtm unix.RtMsg
	rtm.Family, rtm.Dst_len, rtm.Src_len = msgs[0].Data[0], msgs[0].Data[1], msgs[0].Data[2]
	// The parser reads attributes of route messages only.
	m := msgs[0]
	m.Header.Type = unix.RTM_NEWROUTE
	as, err := syscall.ParseNetlinkRouteAttr(&m)
	if err != nil {
		t.Fatal(err)
	}
	out := map[uint16][]byte{}
	for _, a := range as {
		out[a.Attr.Type] = a.Value
	}
	return rtm, out
}

// The request carries the mark, and for a device's packet the incoming
// interface and its source; without a mark there is no mark attribute.
func TestRouteRequest(t *testing.T) {
	rtm, a := attrs(t, routeRequest(routeQuery{
		dst: netip.MustParseAddr("192.0.2.1"), mark: tunnelMarkValue,
		iif: 7, src: netip.MustParseAddr("198.51.100.2"),
	}))
	if rtm.Family != unix.AF_INET || rtm.Dst_len != 32 || rtm.Src_len != 32 {
		t.Errorf("rtmsg %+v", rtm)
	}
	if got := netip.AddrFrom4([4]byte(a[unix.RTA_DST])); got.String() != "192.0.2.1" {
		t.Errorf("dst %s", got)
	}
	if got := binary.NativeEndian.Uint32(a[unix.RTA_MARK]); got != tunnelMarkValue {
		t.Errorf("mark %#x", got)
	}
	if got := binary.NativeEndian.Uint32(a[unix.RTA_IIF]); got != 7 {
		t.Errorf("iif %d", got)
	}
	if got := netip.AddrFrom4([4]byte(a[unix.RTA_SRC])); got.String() != "198.51.100.2" {
		t.Errorf("src %s", got)
	}

	rtm, a = attrs(t, routeRequest(routeQuery{dst: netip.MustParseAddr("2001:db8::1")}))
	if rtm.Family != unix.AF_INET6 || rtm.Dst_len != 128 || len(a[unix.RTA_DST]) != 16 {
		t.Errorf("IPv6 rtmsg %+v dst %x", rtm, a[unix.RTA_DST])
	}
	for _, typ := range []uint16{unix.RTA_MARK, unix.RTA_IIF, unix.RTA_SRC} {
		if _, ok := a[typ]; ok {
			t.Errorf("unmarked router's own lookup carries attribute %d", typ)
		}
	}
	// A source of the other family is not sent: the kernel would refuse it.
	_, a = attrs(t, routeRequest(routeQuery{dst: netip.MustParseAddr("2001:db8::1"), iif: 7, src: netip.MustParseAddr("198.51.100.2")}))
	if _, ok := a[unix.RTA_IIF]; ok {
		t.Error("IPv6 lookup with an IPv4 source")
	}
}

// reply builds a kernel answer: one netlink message of typ with body.
func reply(typ uint16, body []byte) []byte {
	b := make([]byte, unix.SizeofNlMsghdr, unix.SizeofNlMsghdr+len(body))
	binary.NativeEndian.PutUint32(b[0:], uint32(unix.SizeofNlMsghdr+len(body)))
	binary.NativeEndian.PutUint16(b[4:], typ)
	return append(b, body...)
}

func routeReply(rtnType uint8, oif int) []byte {
	body := make([]byte, unix.SizeofRtMsg)
	body[0], body[1] = unix.AF_INET, 32
	body[7] = rtnType // rtm_type
	if oif != 0 {
		a := make([]byte, 8)
		binary.NativeEndian.PutUint16(a[0:], 8)
		binary.NativeEndian.PutUint16(a[2:], unix.RTA_OIF)
		binary.NativeEndian.PutUint32(a[4:], uint32(oif))
		body = append(body, a...)
	}
	return reply(unix.RTM_NEWROUTE, body)
}

func TestParseRouteReply(t *testing.T) {
	if idx, err := parseRouteReply(routeReply(unix.RTN_UNICAST, 5)); err != nil || idx != 5 {
		t.Errorf("unicast: %d %v, want 5", idx, err)
	}
	if _, err := parseRouteReply(routeReply(unix.RTN_UNREACHABLE, 1)); !errors.Is(err, syscall.ENETUNREACH) {
		t.Errorf("unreachable route (IPv6): %v", err)
	}
	e := make([]byte, 4)
	errno := -int32(syscall.EHOSTUNREACH)
	binary.NativeEndian.PutUint32(e, uint32(errno))
	if _, err := parseRouteReply(reply(unix.NLMSG_ERROR, e)); !errors.Is(err, syscall.EHOSTUNREACH) {
		t.Errorf("error answer (IPv4): %v", err)
	}
	if _, err := parseRouteReply(routeReply(unix.RTN_UNICAST, 0)); err == nil {
		t.Error("a route without an interface parsed")
	}
}
