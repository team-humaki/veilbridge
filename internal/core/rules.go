package core

import (
	"net/netip"
	"slices"
	"strings"
)

// RuleState is what a routing rule does on the device right now (#47). The
// rules screen shows it first: people come to it asking why something does
// not open, and the answer must not need opening the rule.
//
// For a subnet rule in place, the state is the kernel's answer, not the
// panel's reasoning: a few addresses of the rule's network (the first, the
// middle, the last) are looked up in the device's routing with the mark the
// rules in place give them, and the state says where they go. Overlapping
// rules, the connection's own networks and the router's own routes are all
// already in that answer.
type RuleState string

const (
	// RuleActive: the rule's addresses go the way it asks.
	RuleActive RuleState = "active"
	// RuleBlocked: a rule through the connection whose addresses are all
	// refused (D-107: refused, not sent directly, like a Keenetic policy
	// holding one connection); Reason says why.
	RuleBlocked RuleState = "blocked"
	// RuleOverridden: none of the rule's addresses goes the way it asks:
	// another rule decides them, or a direct rule asks for addresses the
	// connection itself carries; Reason and Paths say which.
	RuleOverridden RuleState = "overridden"
	// RulePartly: the rule's addresses do not all go the same way; Paths
	// says which went where.
	RulePartly RuleState = "partly"
	// RulePending: a domain rule. It is kept but enforcing it needs the
	// router to answer DNS itself (M6).
	RulePending RuleState = "pending"
	// RuleApplying: saved, but not in the set the device has in place:
	// added or changed since the last apply.
	RuleApplying RuleState = "applying"
	// RuleRefused: the device cannot say where the rule's traffic goes (the
	// lookup failed, or the network is only addresses the router keeps to
	// itself); Reason says why in the device's words.
	RuleRefused RuleState = "refused"
)

// Reasons for a blocked or overridden rule.
const (
	// No connection is chosen.
	BlockedNoConnection = "noConnection"
	// A connection is chosen and not running.
	BlockedConnectionDown = "connectionDown"
	// The connection runs, but its networks do not take these addresses.
	BlockedOutsideNetworks = "outsideConnection"
	// The device cannot route into the connection at all; the status says
	// why once, in its refusal.
	BlockedRefusal = "deviceRefusal"
	// Another rule decides the addresses (a direct rule wins over a rule
	// through the connection).
	OverriddenByRule = "otherRule"
	// A direct rule for addresses the connection itself carries: its own
	// networks reach the whole local network without a rule (D-107).
	InsideConnectionNetworks = "insideConnectionNetworks"
)

// ConnectionState is whether the connection rules "through the connection"
// use is running. Whether it carries traffic is not judged here: the screen
// shows the facts (the last handshake) instead of a guess.
type ConnectionState string

const (
	// ConnectionUp: the chosen connection is running on the device.
	ConnectionUp ConnectionState = "up"
	// ConnectionDown: a connection is chosen and not running (being
	// brought back, or failing to).
	ConnectionDown ConnectionState = "down"
	ConnectionNone ConnectionState = "none"
)

// RulesConnection is the connection every rule "through the connection" uses:
// one is active at a time, chosen on the VPN screen.
type RulesConnection struct {
	// NodeID and Name are empty when no connection is chosen.
	NodeID string          `json:"nodeId,omitempty"`
	Name   string          `json:"name,omitempty"`
	State  ConnectionState `json:"state" enum:"up,down,none"`
	// HandshakeAgeSec is how long ago the connection last heard its
	// server; -1 when it never has. WireGuard renews its keys about every
	// two minutes while anything flows, and drops them after three.
	HandshakeAgeSec int64 `json:"handshakeAgeSec"`
	// Networks are the networks the connection carries (its table): a
	// default route is written as 0.0.0.0/0 or ::/0. Empty while it is not up.
	Networks []string `json:"networks,omitempty"`
	// Detail is the engine's own words when it reports an error.
	Detail string `json:"detail,omitempty"`
}

// RoutingState is what the device says about the rule set as a whole.
type RoutingState struct {
	// Applied is the rule set whose marks the device was last given; nil if
	// none is known to be loaded.
	Applied []RouteRule
	// Marked: the marking table is loaded now, checked on the device. When
	// it is not, nothing is marked and every address is asked unmarked.
	Marked bool
	// Refusal is the device's reason it cannot route into the connection
	// at all (no "lan" firewall zone, an engine without an interface).
	Refusal string
	// Err is what is wrong with the routing in place now: the marking table
	// or the connection's rules gone since they were put in place.
	Err string
	// ApplyErr is the last apply's error. nft loads a set atomically, so
	// the set applied before stays in place and keeps working; only the
	// rules saved since are not applied.
	ApplyErr string
}

// PathLookup asks the device where traffic of a device on the local network
// to addr goes, marked for the connection or not: the kernel's own routing
// decision, the same one the device's traffic gets.
type PathLookup func(addr netip.Addr, marked bool) (ProbeVia, error)

// RulePath is where traffic to one address of a rule's network goes.
type RulePath struct {
	Address string   `json:"address"`
	Via     ProbeVia `json:"via" enum:"connection,direct,blocked"`
	// Rule is the rule in place that decides the address, when it is not
	// the rule itself. Its ID is empty when it was deleted and not applied
	// yet: deleted, it still acts until then.
	Rule *RouteRule `json:"rule,omitempty"`
}

// RuleStatus is a rule with its state on the device.
type RuleStatus struct {
	RouteRule
	State RuleState `json:"state" enum:"active,blocked,overridden,partly,pending,applying,refused"`
	// Reason qualifies the state: one of the codes above for a blocked or
	// overridden rule, the device's words for a refused or applying one.
	Reason string `json:"reason,omitempty"`
	// Paths are the addresses looked up and where each went.
	Paths []RulePath `json:"paths,omitempty"`
	// Overrides lists the rules through the connection that this direct
	// rule carves an exception out of: direct wins where they overlap.
	Overrides []string `json:"overrides,omitempty"`
}

// RulesStatus is the rules screen in one answer.
type RulesStatus struct {
	Connection RulesConnection `json:"connection"`
	Rules      []RuleStatus    `json:"rules"`
	// Refusal is set when the device cannot route into the connection at
	// all; the screen says it once, above the list.
	Refusal string `json:"refusal,omitempty"`
	// Error is what is wrong with the routing in place now (the marking or
	// the connection's rules gone); the rules' states show what the device
	// does meanwhile.
	Error string `json:"error,omitempty"`
	// Unapplied: the saved rules differ from the set in place (a rule was
	// added, changed or deleted and not applied yet). A deleted rule is no
	// longer listed but still acts until then.
	Unapplied bool `json:"unapplied"`
	// ApplyError is why the last apply failed; the set before it is still
	// the one in place.
	ApplyError string `json:"applyError,omitempty"`
}

// EvaluateRules gives every rule its state from what the device reports.
// Every rule in place gets the kernel's answer for its addresses, whatever is
// wrong elsewhere: a refusal or an error is said once, above the list, and
// the rules show what the device does meanwhile (blocked, or a leak).
func EvaluateRules(rules []RouteRule, conn RulesConnection, rs RoutingState, lookup PathLookup) RulesStatus {
	out := RulesStatus{Connection: conn, Rules: make([]RuleStatus, 0, len(rules)), Refusal: rs.Refusal,
		Error: rs.Err, Unapplied: !sameRules(rules, rs.Applied), ApplyError: rs.ApplyErr}
	saved := map[ruleKey]string{}
	for _, r := range rules {
		if _, ok := saved[keyOf(r)]; !ok {
			saved[keyOf(r)] = r.ID
		}
	}
	inPlace := map[ruleKey]bool{}
	for _, r := range rs.Applied {
		inPlace[keyOf(r)] = true
	}
	m := newMatcher(rs.Applied)
	for _, r := range rules {
		st := RuleStatus{RouteRule: r}
		switch {
		case r.Kind == RuleDomain:
			st.State = RulePending
		case !inPlace[keyOf(r)]:
			st.State, st.Reason = RuleApplying, rs.ApplyErr
		default:
			if r.Target == TargetDirect && rs.Marked {
				st.Overrides = savedIDs(overlapping(r, rs.Applied, TargetTunnel), saved)
			}
			st.State, st.Reason, st.Paths = pathState(r, m, rs, saved, conn, lookup)
		}
		out.Rules = append(out.Rules, st)
	}
	return out
}

// pathState looks a rule's addresses up and says what the answers mean for it.
func pathState(r RouteRule, applied *matcher, rs RoutingState, saved map[ruleKey]string, conn RulesConnection, lookup PathLookup) (RuleState, string, []RulePath) {
	p, ok := parseRulePrefix(r.Value)
	if !ok {
		// The generator refuses such a value, so it cannot be in place.
		return RuleRefused, "not a network: " + r.Value, nil
	}
	if lookup == nil {
		return RuleRefused, "this device cannot say where traffic goes", nil
	}
	want := ProbeViaDirect
	if r.Target == TargetTunnel {
		want = ProbeViaConnection
	}
	var (
		paths   []RulePath
		count   = map[ProbeVia]int{}
		byOther bool
		inside  bool
	)
	nets := conn.Networks
	for _, a := range sampleAddrs(p) {
		m := applied.match(a)
		if !rs.Marked {
			// Without the marking table nothing carries a mark, and no
			// rule decides anything: every address is asked unmarked.
			m = nil
		}
		via, err := lookup(a, m != nil && m.Target == TargetTunnel)
		if err != nil {
			return RuleRefused, err.Error(), nil
		}
		path := RulePath{Address: a.String(), Via: via}
		// Another rule with the same target treats the address the same
		// way; one with the other target is what decides it.
		if m != nil && m.Target != r.Target {
			other := *m
			other.ID = saved[keyOf(other)]
			path.Rule = &other
			byOther = true
		}
		inside = inside || inNetworks(a, nets)
		paths = append(paths, path)
		count[via]++
	}
	n := len(paths)
	if n == 0 {
		return RuleRefused, "the router keeps these addresses to itself (loopback, link-local, multicast); no rule routes them", nil
	}
	via := paths[0].Via
	switch {
	case count[want] == n:
		return RuleActive, "", paths
	case count[via] != n:
		return RulePartly, "", paths
	case via == ProbeViaBlocked:
		switch {
		case rs.Refusal != "":
			return RuleBlocked, BlockedRefusal, paths
		case conn.State == ConnectionNone:
			return RuleBlocked, BlockedNoConnection, paths
		case conn.State == ConnectionDown:
			return RuleBlocked, BlockedConnectionDown, paths
		case !inside:
			return RuleBlocked, BlockedOutsideNetworks, paths
		}
		// Running, the addresses in its networks, and still refused: the
		// kernel's answer stands without a reason the panel would guess.
		return RuleBlocked, "", paths
	case byOther:
		return RuleOverridden, OverriddenByRule, paths
	case via == ProbeViaConnection:
		return RuleOverridden, InsideConnectionNetworks, paths
	}
	// None goes the way the rule asks, and no rule decided otherwise (an
	// address of the router's own, or nothing marked while the marking
	// table is gone): the paths say where.
	return RuleOverridden, "", paths
}

// inNetworks reports whether a is in one of the connection's networks.
func inNetworks(a netip.Addr, nets []string) bool {
	for _, n := range nets {
		if p, ok := parseRulePrefix(n); ok && p.Contains(a) {
			return true
		}
	}
	return false
}

// sampleAddrs are the addresses of p looked up for its state: the first, the
// middle and the last host, or all of a network of one or two addresses.
// Three lookups cannot see every exception carved out of a large network, but
// they see the common ones (half of it, a smaller network at either end), and
// each answer is the device's own.
//
// Addresses the router keeps to itself are stepped over: the kernel answers
// for loopback, multicast and link-local addresses from its local table,
// before any rule, so "everything through the connection" would read as
// partly. A network made only of them gives no address (nothing to ask).
func sampleAddrs(p netip.Prefix) []netip.Addr {
	p = p.Masked()
	first := p.Addr()
	last := lastAddr(p)
	var out []netip.Addr
	if first.BitLen()-p.Bits() <= 1 {
		out = []netip.Addr{first, last}
	} else {
		// Not the network's own address nor its broadcast: the router may
		// hold those as local routes.
		b := first.AsSlice()
		b[p.Bits()/8] |= 0x80 >> (p.Bits() % 8)
		mid, _ := netip.AddrFromSlice(b)
		out = []netip.Addr{first.Next(), mid, last.Prev()}
	}
	for i, a := range out {
		out[i] = outsideReserved(a, p, i == len(out)-1)
	}
	out = slices.DeleteFunc(out, func(a netip.Addr) bool { return !a.IsValid() })
	return slices.Compact(out)
}

// reserved are the ranges the kernel answers from its local table or never
// forwards: a rule's traffic to them is not the rule's to route.
var reserved = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("127.0.0.0/8"),
	netip.MustParsePrefix("169.254.0.0/16"),
	netip.MustParsePrefix("224.0.0.0/3"), // multicast and the reserved block, broadcast included
	netip.MustParsePrefix("::/8"),        // unspecified, loopback, IPv4-mapped
	netip.MustParsePrefix("fe80::/10"),
	netip.MustParsePrefix("ff00::/8"),
}

// Reserved reports whether a is in a range the kernel answers from its local
// table or never forwards (loopback, link-local, multicast, broadcast, the
// unspecified address): no rule routes traffic to it.
func Reserved(a netip.Addr) bool {
	a = a.Unmap()
	for _, r := range reserved {
		if r.Contains(a) {
			return true
		}
	}
	return false
}

// outsideReserved moves a out of any reserved range, staying inside p: past
// the range's end, or before its start for the last address. The invalid
// address when p has none outside them there.
func outsideReserved(a netip.Addr, p netip.Prefix, last bool) netip.Addr {
	for moved := true; moved; {
		moved = false
		for _, r := range reserved {
			if !r.Contains(a) {
				continue
			}
			if last {
				a = r.Masked().Addr().Prev()
			} else {
				a = lastAddr(r).Next()
			}
			if !a.IsValid() || !p.Contains(a) {
				return netip.Addr{}
			}
			moved = true
		}
	}
	return a
}

// lastAddr is the highest address of p.
func lastAddr(p netip.Prefix) netip.Addr {
	b := p.Masked().Addr().AsSlice()
	for i := p.Bits(); i < len(b)*8; i++ {
		b[i/8] |= 0x80 >> (i % 8)
	}
	a, _ := netip.AddrFromSlice(b)
	return a
}

type ruleKey struct {
	kind   RuleKind
	value  string
	target Target
}

func keyOf(r RouteRule) ruleKey {
	return ruleKey{r.Kind, strings.TrimSpace(r.Value), r.Target}
}

// sameRules compares rule sets by what they do (kind, value, target), not by
// notes or order.
func sameRules(a, b []RouteRule) bool {
	count := map[ruleKey]int{}
	for _, r := range a {
		count[keyOf(r)]++
	}
	for _, r := range b {
		count[keyOf(r)]--
	}
	for _, n := range count {
		if n != 0 {
			return false
		}
	}
	return true
}

// overlapping lists the subnet rules with target t that overlap r.
func overlapping(r RouteRule, rules []RouteRule, t Target) []RouteRule {
	rp, ok := parseRulePrefix(r.Value)
	if !ok {
		return nil
	}
	var out []RouteRule
	for _, o := range rules {
		if o.Kind != RuleSubnet || o.Target != t {
			continue
		}
		if op, ok := parseRulePrefix(o.Value); ok && op.Overlaps(rp) {
			out = append(out, o)
		}
	}
	return out
}

// SavedID is the saved ID of the rule that does what r does (kind, value,
// target), or "" when none does.
func SavedID(r RouteRule, saved []RouteRule) string {
	for _, s := range saved {
		if keyOf(s) == keyOf(r) {
			return s.ID
		}
	}
	return ""
}

// savedIDs names rules of the set in place by their saved IDs: an ID in the
// set in place may since have been given to another rule. A rule deleted and
// not applied yet has none and is left out.
func savedIDs(rules []RouteRule, saved map[ruleKey]string) []string {
	var ids []string
	for _, r := range rules {
		if id := saved[keyOf(r)]; id != "" {
			ids = append(ids, id)
		}
	}
	return ids
}

// parseRulePrefix reads a subnet rule's value. Only a prefix is a valid value
// (the rule generator refuses a bare address), so only a prefix parses here.
func parseRulePrefix(v string) (netip.Prefix, bool) {
	p, err := netip.ParsePrefix(strings.TrimSpace(v))
	if err != nil {
		return netip.Prefix{}, false
	}
	return p.Masked(), true
}

// matcher is MatchRule over rules parsed once: the status asks about a few
// addresses of every rule, and parsing every rule for each was quadratic.
type matcher struct {
	rules    []RouteRule
	prefixes []netip.Prefix
}

func newMatcher(rules []RouteRule) *matcher {
	m := &matcher{}
	for _, r := range rules {
		if r.Kind != RuleSubnet {
			continue
		}
		if p, ok := parseRulePrefix(r.Value); ok {
			m.rules = append(m.rules, r)
			m.prefixes = append(m.prefixes, p)
		}
	}
	return m
}

func (m *matcher) match(addr netip.Addr) *RouteRule {
	var tunnel *RouteRule
	for i, p := range m.prefixes {
		if !p.Contains(addr) {
			continue
		}
		if m.rules[i].Target == TargetDirect {
			return &m.rules[i]
		}
		if tunnel == nil {
			tunnel = &m.rules[i]
		}
	}
	return tunnel
}

// MatchRule finds the rule that decides where traffic to addr goes, the way
// the device does it: a direct rule wins over a rule through the connection.
// Nil when no subnet rule covers the address.
func MatchRule(addr netip.Addr, rules []RouteRule) *RouteRule {
	return newMatcher(rules).match(addr)
}

// ProbeVia is where traffic to a probed address went.
type ProbeVia string

const (
	ProbeViaConnection ProbeVia = "connection"
	ProbeViaDirect     ProbeVia = "direct"
	// ProbeViaBlocked: refused by the device's rules (the connection's
	// refusal), not merely without a route: traffic no rule marks and no
	// route takes still goes "direct", nowhere.
	ProbeViaBlocked ProbeVia = "blocked"
)

// RouteProbe answers "where does traffic of a device on the network to this
// address go" (D-83): the path the kernel picks for it, the connection it
// leaves through and its public address, and whether the address answered.
// The path is the device's own routing decision for traffic marked the way
// the rules in place mark the devices' traffic, not an assumption.
type RouteProbe struct {
	Target string `json:"target"`
	// Address is the IP the target resolved to and was probed at.
	Address string `json:"address"`
	// Rule is the rule in place that decided the path; nil when none covers
	// the address (then the connection's own networks, or directly).
	Rule *RouteRule `json:"rule,omitempty"`
	Via  ProbeVia   `json:"via" enum:"connection,direct,blocked"`
	// Connection names the connection when Via is "connection".
	Connection string `json:"connection,omitempty"`
	// EgressIP is the public address the traffic leaves with, when the
	// device could measure it.
	EgressIP string `json:"egressIp,omitempty"`
	// Answered: the address accepted or refused a connection on Port.
	Answered  bool  `json:"answered"`
	Port      int   `json:"port"`
	LatencyMs int64 `json:"latencyMs,omitempty"`
	// NoRoute: the device has no route to the address at all (no IPv6
	// upstream, the uplink down). Via is then "direct" only in the sense
	// that no rule is behind it: nothing leaves.
	NoRoute bool `json:"noRoute,omitempty"`
	// Detail is the device's own words for what it saw.
	Detail string `json:"detail,omitempty"`
}
