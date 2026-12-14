package openwrt

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/veilbridge-os/veilbridge/internal/core"
)

// routeProber answers "where does traffic of a device on the network to this
// address go" (D-83). The path is the kernel's own forwarding decision for a
// packet from a device on the local network, arriving on the interface the
// rules mark, with the mark the rules in place would put on it: it goes
// through the same ip rules and names the interface the traffic leaves by, or
// refuses it. Nothing is assumed from the rules but the mark.
//
// What the question leaves out: marks other packages put on the same packet
// (mwan3, pbr: their policies by mark are not asked), the device's own source
// address (a stand-in from the same network is used), and the firewall (a
// route lookup goes through routing only, not through fw4's chains). Policies
// by incoming interface or source are asked. The connection attempt is the
// router's own: those policies apply to the question, not to the attempt.
type routeProber struct {
	// tunnel names the active connection's interface, the node and the
	// connection; "" when no kernel tunnel is up.
	tunnel func() (dev, node, name string)
	// egressTunnel and egressDirect measure the public address traffic
	// leaves with; "" when it could not be measured.
	egressTunnel func() string
	egressDirect func() string

	// Seams for tests: resolve looks a name up; route asks the kernel which
	// interface (by index) traffic leaves by; ifIndex and ifName translate
	// between interface names and indexes; ingress gives the interface a
	// device's traffic arrives on and a source address on each family's
	// network there; dial connects a marked TCP socket; own reports an
	// address assigned to the router itself.
	resolve func(ctx context.Context, host string) ([]netip.Addr, error)
	route   func(q routeQuery) (int, error)
	ifIndex func(name string) (int, error)
	ifName  func(index int) string
	ingress func(dev string) (lanSide, bool)
	dial    func(ctx context.Context, addr netip.AddrPort, mark int) error
	own     func(addr netip.Addr) bool
	now     func() time.Time

	// The connection's public address is asked of somebody outside, through
	// the tunnel (up to 15 s); it is kept for a minute per interface so a
	// person checking several rules does not wait for it every time. Kept
	// per node: every node's interface has the same name.
	egressMu   sync.Mutex
	egressNode string
	egressIP   string
	egressAt   time.Time
}

// routeQuery is one route lookup: to dst with mark; with iif and src, as a
// packet from src arriving on interface iif (forwarded), else as the router's
// own.
type routeQuery struct {
	dst  netip.Addr
	mark int
	iif  int
	src  netip.Addr
}

// lanSide is where the devices' traffic comes from: the interface it arrives
// on and an address on its network per family (invalid when the interface
// has none in that family).
type lanSide struct {
	index      int
	src4, src6 netip.Addr
}

const egressTTL = time.Minute

func (p *routeProber) tunnelEgress(node string) string {
	if p.egressTunnel == nil {
		return ""
	}
	p.egressMu.Lock()
	defer p.egressMu.Unlock()
	if node == p.egressNode && p.egressIP != "" && p.now().Sub(p.egressAt) < egressTTL {
		return p.egressIP
	}
	ip := p.egressTunnel()
	if ip != "" {
		p.egressNode, p.egressIP, p.egressAt = node, ip, p.now()
	}
	return ip
}

// probeTimeout bounds the connection attempt: long enough for a server on the
// far side of a tunnel, short enough for a person waiting at the screen.
const probeTimeout = 5 * time.Second

func newRouteProber() *routeProber {
	return &routeProber{
		resolve: func(ctx context.Context, host string) ([]netip.Addr, error) {
			return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		},
		route: lookupRoute,
		ifIndex: func(name string) (int, error) {
			ifi, err := net.InterfaceByName(name)
			if err != nil {
				return 0, err
			}
			return ifi.Index, nil
		},
		ifName: func(index int) string {
			if ifi, err := net.InterfaceByIndex(index); err == nil {
				return ifi.Name
			}
			return "interface " + strconv.Itoa(index)
		},
		ingress: lanSideOf,
		dial:    dialMarked,
		own:     ownAddress,
		now:     time.Now,
	}
}

// pathView is one look at the device: the connection's interface and where
// the devices' traffic arrives, read once for every address asked about. The
// rules screen asks about a few addresses per rule on every refresh.
type pathView struct {
	p      *routeProber
	tunIdx int
	node   string
	conn   string
	lan    lanSide
	hasLAN bool
}

// view reads the connection and the local network's side once. ingress are
// the interfaces the marking rules match, in the set in place.
func (p *routeProber) view(ingress []string) *pathView {
	v := &pathView{p: p}
	if p.tunnel != nil {
		if dev, node, name := p.tunnel(); dev != "" {
			if idx, err := p.ifIndex(dev); err == nil {
				v.tunIdx, v.node, v.conn = idx, node, name
			}
		}
	}
	if len(ingress) > 0 && p.ingress != nil {
		v.lan, v.hasLAN = p.ingress(ingress[0])
	}
	return v
}

// Lookup is the rules screen's path for one address (core.PathLookup): the
// same question the probe asks, without connecting.
func (v *pathView) Lookup(addr netip.Addr, marked bool) (core.ProbeVia, error) {
	mark := 0
	if marked {
		mark = tunnelMarkValue
	}
	via, _, err := v.route(addr, mark)
	if via == core.ProbeViaBlocked {
		return via, nil
	}
	return via, err
}

// route asks the kernel where traffic to addr with mark goes. A refusal of
// marked traffic is the connection's ("blocked"); unmarked traffic without a
// route goes "direct", nowhere (oif 0).
func (v *pathView) route(addr netip.Addr, mark int) (core.ProbeVia, int, error) {
	q := routeQuery{dst: addr, mark: mark}
	src := v.lan.src4
	if addr.Unmap().Is6() {
		src = v.lan.src6
	}
	if v.hasLAN && src.IsValid() {
		q.iif, q.src = v.lan.index, src
	}
	oif, err := v.p.route(q)
	if errors.Is(err, syscall.EINVAL) && q.iif != 0 {
		// A packet the kernel would not forward (a blackhole route of
		// another package, a martian): asked again as the router's own. A
		// martian stand-in source gets the router's own answer instead.
		q.iif, q.src = 0, netip.Addr{}
		oif, err = v.p.route(q)
	}
	if errors.Is(err, syscall.EINVAL) {
		// The router's own question answered EINVAL: a blackhole route,
		// a refusal like the others.
		err = syscall.EHOSTUNREACH
	}
	switch {
	case isUnreachable(err) && mark != 0:
		return core.ProbeViaBlocked, 0, err
	case isUnreachable(err):
		return core.ProbeViaDirect, 0, nil
	case err != nil:
		return "", 0, fmt.Errorf("ask the kernel for the path to %s: %w", addr, err)
	case v.tunIdx != 0 && oif == v.tunIdx:
		return core.ProbeViaConnection, oif, nil
	}
	return core.ProbeViaDirect, oif, nil
}

// ownAddress reports whether addr is assigned to one of the router's
// interfaces.
func ownAddress(addr netip.Addr) bool {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return false
	}
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok {
			if ip, ok := netip.AddrFromSlice(n.IP); ok && ip.Unmap() == addr.Unmap() {
				return true
			}
		}
	}
	return false
}

// Probe resolves target, finds the rule that decides its path, and reports
// the path the kernel picks, the public address it leaves with, and whether
// the address answered on port (443 when 0). rules are the set in place,
// ingress the interfaces its marking matches.
func (p *routeProber) Probe(target string, port int, rules []core.RouteRule, ingress []string) (core.RouteProbe, error) {
	target = strings.TrimSpace(target)
	if !validHost(target) {
		return core.RouteProbe{}, core.Refuse("target", fmt.Errorf("%q is not an address or a name", target))
	}
	if port == 0 {
		port = 443
	}
	if port < 1 || port > 65535 {
		return core.RouteProbe{}, core.Refuse("port", fmt.Errorf("port %d is out of range 1-65535", port))
	}
	ctx, cancel := context.WithTimeout(context.Background(), probeTimeout)
	defer cancel()
	addr, err := p.address(ctx, target)
	if err != nil {
		return core.RouteProbe{}, err
	}
	if core.Reserved(addr) {
		// Loopback, link-local, multicast, broadcast: the router answers
		// these from its local table, before any rule; no device's traffic
		// to them is routed.
		return core.RouteProbe{}, core.Refuse("target", fmt.Errorf("%s is an address the router keeps to itself, not one traffic is routed to", addr))
	}
	if p.own != nil && p.own(addr) {
		// The kernel answers an address of the router's own from its local
		// table, ahead of every rule: under a rule "through" it would read
		// as traffic leaving directly, a leak that is not one.
		return core.RouteProbe{}, core.Refuse("target", fmt.Errorf("%s is an address of the router itself, not one traffic is routed to", addr))
	}
	out := core.RouteProbe{Target: target, Address: addr.String(), Port: port}

	mark := 0
	if r := core.MatchRule(addr, rules); r != nil {
		rule := *r
		out.Rule = &rule
		if r.Target == core.TargetTunnel {
			mark = tunnelMarkValue
		}
	}

	v := p.view(ingress)
	out, oif, done, err := v.path(out, addr, mark)
	if err != nil || done {
		return out, err
	}

	start := p.now()
	derr := p.dial(ctx, netip.AddrPortFrom(addr, uint16(port)), mark)
	switch {
	case derr == nil || errors.Is(derr, syscall.ECONNREFUSED):
		// A refusal is an answer: the address is there and said no.
		out.Answered = true
		out.LatencyMs = p.now().Sub(start).Milliseconds()
	case isUnreachable(derr):
		// Either the path changed under the probe (the connection went
		// down, so the kernel now refuses it), or a router further on said
		// the host is unreachable. Only the first is our refusal.
		again, _, done, perr := p.view(ingress).path(out, addr, mark)
		if perr != nil {
			return core.RouteProbe{}, perr
		}
		if done {
			return again, nil
		}
		out.Detail += "; no answer: " + derr.Error()
	default:
		out.Detail += "; no answer: " + derr.Error()
	}

	switch out.Via {
	case core.ProbeViaConnection:
		out.EgressIP = p.tunnelEgress(v.node)
	case core.ProbeViaDirect:
		// The uplink's public address is the exit only where the device's
		// traffic leaves the way the router's own does (not to a host on
		// the local network, nor by a static route to another gateway).
		if own, err := p.route(routeQuery{dst: addr}); err == nil && own == oif && p.egressDirect != nil {
			out.EgressIP = p.egressDirect()
		}
	}
	return out, nil
}

// path fills out with where traffic to addr with mark goes. done means the
// answer is final: the device refuses it (marked) or has no route (unmarked).
func (v *pathView) path(out core.RouteProbe, addr netip.Addr, mark int) (core.RouteProbe, int, bool, error) {
	via, oif, err := v.route(addr, mark)
	out.Via, out.Connection = via, ""
	switch {
	case via == core.ProbeViaBlocked:
		// The connection's refusal: marked traffic found no route in its
		// table (down, or outside its networks).
		out.Detail = err.Error()
		return out, 0, true, nil
	case err != nil:
		return core.RouteProbe{}, 0, true, err
	case oif == 0:
		// No route at all (no IPv6 upstream, the uplink down): not a
		// rule's doing.
		out.NoRoute = true
		out.Detail = "no route"
		return out, 0, true, nil
	case via == core.ProbeViaConnection:
		out.Connection = v.conn
	}
	out.Detail = "leaves by " + v.p.ifName(oif)
	return out, oif, false, nil
}

// lanSideOf reads the interface a device's traffic arrives on and picks, per
// family, an address on its network that is none of the router's own there: a
// stand-in for a device. Link-local addresses do not count (no device's
// internet traffic comes from one); for IPv6 a global address is preferred,
// since OpenWrt ties its IPv6 default route to the delegated prefix and a
// unique local source would find no route.
func lanSideOf(dev string) (lanSide, bool) {
	ifi, err := net.InterfaceByName(dev)
	if err != nil {
		return lanSide{}, false
	}
	addrs, err := ifi.Addrs()
	if err != nil {
		return lanSide{}, false
	}
	var own []netip.Addr
	var nets []netip.Prefix
	for _, a := range addrs {
		n, ok := a.(*net.IPNet)
		if !ok {
			continue
		}
		ip, ok := netip.AddrFromSlice(n.IP)
		if !ok || ip.Unmap().IsLinkLocalUnicast() {
			continue
		}
		bits, _ := n.Mask.Size()
		own = append(own, ip.Unmap())
		nets = append(nets, netip.PrefixFrom(ip.Unmap(), bits))
	}
	side := lanSide{index: ifi.Index}
	ula := netip.MustParsePrefix("fc00::/7")
	for _, p := range nets {
		host := standIn(p, own)
		switch {
		case !host.IsValid():
		case host.Is4() && !side.src4.IsValid():
			side.src4 = host
		case host.Is6() && (!side.src6.IsValid() || ula.Contains(side.src6) && !ula.Contains(host)):
			side.src6 = host
		}
	}
	return side, true
}

// standIn is an address of p that is not the network's own address, nor its
// broadcast, nor any of own; the invalid address when the first few are all
// taken or p has no room for one.
func standIn(p netip.Prefix, own []netip.Addr) netip.Addr {
	if p.Addr().BitLen()-p.Bits() < 2 {
		return netip.Addr{}
	}
	a := p.Masked().Addr()
	for range 16 {
		a = a.Next()
		if !p.Contains(a) || a.Is4() && !p.Contains(a.Next()) {
			break
		}
		if !slices.Contains(own, a) {
			return a
		}
	}
	return netip.Addr{}
}

// address returns target as an IP, resolving a name; IPv4 first, the family
// every LAN has.
func (p *routeProber) address(ctx context.Context, target string) (netip.Addr, error) {
	if a, err := netip.ParseAddr(target); err == nil {
		return a.Unmap(), nil
	}
	addrs, err := p.resolve(ctx, target)
	if err != nil {
		return netip.Addr{}, core.Refuse("target", fmt.Errorf("could not resolve %q: %w", target, err))
	}
	for _, a := range addrs {
		if a.Unmap().Is4() {
			return a.Unmap(), nil
		}
	}
	if len(addrs) == 0 {
		return netip.Addr{}, core.Refuse("target", fmt.Errorf("%q has no address", target))
	}
	return addrs[0], nil
}

// isUnreachable reports a refusing route: unreachable (ENETUNREACH,
// EHOSTUNREACH) or prohibit (EACCES), whoever put it there.
func isUnreachable(err error) bool {
	return errors.Is(err, syscall.ENETUNREACH) || errors.Is(err, syscall.EHOSTUNREACH) || errors.Is(err, syscall.EACCES)
}

func dialMarked(ctx context.Context, addr netip.AddrPort, mark int) error {
	d := net.Dialer{Control: markSocket(mark)}
	c, err := d.DialContext(ctx, "tcp", net.JoinHostPort(addr.Addr().String(), strconv.Itoa(int(addr.Port()))))
	if err != nil {
		return err
	}
	return c.Close()
}
