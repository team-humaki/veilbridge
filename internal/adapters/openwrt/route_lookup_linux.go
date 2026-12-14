//go:build linux

package openwrt

import (
	"encoding/binary"
	"fmt"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// lookupRoute asks the kernel which interface traffic to q.dst carrying
// q.mark leaves by, as its index: an RTM_GETROUTE request, the lookup `ip
// route get … mark` makes, sent over netlink because BusyBox ip does not take
// a mark (measured on 23.05 and 25.12). With q.iif and q.src it is the
// forwarding decision for a packet from that address arriving on that
// interface, which is what a device's traffic gets: ip rules matching the
// incoming interface or the source (another package's policy) are part of
// it. A refusing route comes back as ENETUNREACH / EHOSTUNREACH.
func lookupRoute(q routeQuery) (int, error) {
	fd, err := unix.Socket(unix.AF_NETLINK, unix.SOCK_RAW|unix.SOCK_CLOEXEC, unix.NETLINK_ROUTE)
	if err != nil {
		return 0, fmt.Errorf("netlink: %w", err)
	}
	defer unix.Close(fd)
	if err := unix.Bind(fd, &unix.SockaddrNetlink{Family: unix.AF_NETLINK}); err != nil {
		return 0, fmt.Errorf("netlink: %w", err)
	}
	if err := unix.Sendto(fd, routeRequest(q), 0, &unix.SockaddrNetlink{Family: unix.AF_NETLINK}); err != nil {
		return 0, fmt.Errorf("netlink: %w", err)
	}
	buf := make([]byte, 8192)
	n, _, err := unix.Recvfrom(fd, buf, 0)
	if err != nil {
		return 0, fmt.Errorf("netlink: %w", err)
	}
	return parseRouteReply(buf[:n])
}

func rtaAlign(n int) int { return (n + unix.RTA_ALIGNTO - 1) &^ (unix.RTA_ALIGNTO - 1) }

// routeRequest builds an RTM_GETROUTE for q.
func routeRequest(q routeQuery) []byte {
	attr := func(typ uint16, val []byte) []byte {
		b := make([]byte, rtaAlign(unix.SizeofRtAttr+len(val)))
		binary.NativeEndian.PutUint16(b[0:], uint16(unix.SizeofRtAttr+len(val)))
		binary.NativeEndian.PutUint16(b[2:], typ)
		copy(b[unix.SizeofRtAttr:], val)
		return b
	}
	u32 := func(v uint32) []byte {
		b := make([]byte, 4)
		binary.NativeEndian.PutUint32(b, v)
		return b
	}
	dst := q.dst.Unmap()
	family := uint8(unix.AF_INET)
	if dst.Is6() {
		family = unix.AF_INET6
	}
	body := make([]byte, unix.SizeofRtMsg)
	body[0] = family              // rtm_family
	body[1] = uint8(dst.BitLen()) // rtm_dst_len
	body = append(body, attr(unix.RTA_DST, dst.AsSlice())...)
	if q.mark != 0 {
		body = append(body, attr(unix.RTA_MARK, u32(uint32(q.mark)))...)
	}
	if src := q.src.Unmap(); q.iif != 0 && src.IsValid() && src.Is6() == dst.Is6() {
		body[2] = uint8(src.BitLen()) // rtm_src_len
		body = append(body, attr(unix.RTA_SRC, src.AsSlice())...)
		body = append(body, attr(unix.RTA_IIF, u32(uint32(q.iif)))...)
	}
	msg := make([]byte, unix.SizeofNlMsghdr, unix.SizeofNlMsghdr+len(body))
	binary.NativeEndian.PutUint32(msg[0:], uint32(unix.SizeofNlMsghdr+len(body)))
	binary.NativeEndian.PutUint16(msg[4:], unix.RTM_GETROUTE)
	binary.NativeEndian.PutUint16(msg[6:], unix.NLM_F_REQUEST)
	binary.NativeEndian.PutUint32(msg[8:], 1) // seq
	return append(msg, body...)
}

// parseRouteReply reads the kernel's answer: an error, a refusing route, or
// the outgoing interface's index.
func parseRouteReply(b []byte) (int, error) {
	msgs, err := syscall.ParseNetlinkMessage(b)
	if err != nil {
		return 0, fmt.Errorf("netlink: %w", err)
	}
	for _, m := range msgs {
		switch m.Header.Type {
		case unix.NLMSG_ERROR:
			if len(m.Data) < 4 {
				return 0, fmt.Errorf("netlink: short error")
			}
			if errno := -int32(binary.NativeEndian.Uint32(m.Data[0:4])); errno != 0 {
				return 0, syscall.Errno(errno)
			}
		case unix.RTM_NEWROUTE:
			if len(m.Data) < unix.SizeofRtMsg {
				return 0, fmt.Errorf("netlink: short route")
			}
			rtm := (*unix.RtMsg)(unsafe.Pointer(&m.Data[0]))
			switch rtm.Type {
			case unix.RTN_UNREACHABLE, unix.RTN_PROHIBIT, unix.RTN_BLACKHOLE:
				// IPv6 reports a refusing route as a route rather than
				// an error (it points at lo).
				return 0, syscall.ENETUNREACH
			}
			attrs, err := syscall.ParseNetlinkRouteAttr(&m)
			if err != nil {
				return 0, fmt.Errorf("netlink: %w", err)
			}
			for _, a := range attrs {
				if a.Attr.Type == unix.RTA_OIF && len(a.Value) >= 4 {
					return int(binary.NativeEndian.Uint32(a.Value)), nil
				}
			}
			return 0, fmt.Errorf("netlink: the route names no interface")
		}
	}
	return 0, fmt.Errorf("netlink: no answer")
}
