package core

import (
	"errors"
	"net/netip"
	"slices"
	"testing"
)

func sampleRules() []RouteRule {
	return []RouteRule{
		{ID: "t1", Kind: RuleSubnet, Value: "198.51.100.0/24", Target: TargetTunnel},
		{ID: "t2", Kind: RuleSubnet, Value: "192.0.2.0/24", Target: TargetTunnel},
		{ID: "d1", Kind: RuleSubnet, Value: "198.51.100.128/25", Target: TargetDirect},
		{ID: "n1", Kind: RuleDomain, Value: "news.example", Target: TargetTunnel},
	}
}

func states(st RulesStatus) map[string]RuleStatus {
	m := map[string]RuleStatus{}
	for _, r := range st.Rules {
		m[r.ID] = r
	}
	return m
}

func inPlace(rules []RouteRule) RoutingState {
	return RoutingState{Marked: true, Applied: rules}
}

// device stands in for the kernel's routing on the router: marked traffic
// takes the connection's table or is refused; unmarked traffic takes the
// connection's own networks (not its default route) first, then the uplink.
func device(conn RulesConnection) PathLookup {
	var nets []netip.Prefix
	if conn.State == ConnectionUp {
		for _, n := range conn.Networks {
			nets = append(nets, netip.MustParsePrefix(n))
		}
	}
	in := func(a netip.Addr, withDefault bool) bool {
		for _, n := range nets {
			if n.Contains(a) && (withDefault || n.Bits() > 0) {
				return true
			}
		}
		return false
	}
	return func(a netip.Addr, marked bool) (ProbeVia, error) {
		switch {
		case marked && in(a, true):
			return ProbeViaConnection, nil
		case marked:
			return ProbeViaBlocked, nil
		case in(a, false):
			return ProbeViaConnection, nil
		}
		return ProbeViaDirect, nil
	}
}

func TestEvaluateRules(t *testing.T) {
	exit := []string{"0.0.0.0/0", "::/0"}
	up := RulesConnection{NodeID: "n", Name: "Амстердам-1", State: ConnectionUp, Networks: exit}
	down := RulesConnection{NodeID: "n", State: ConnectionDown}
	none := RulesConnection{State: ConnectionNone}
	work := RulesConnection{NodeID: "w", State: ConnectionUp, Networks: []string{"192.0.2.0/25", "10.0.0.0/8"}}
	rules := append(sampleRules(), RouteRule{ID: "t3", Kind: RuleSubnet, Value: "203.0.113.0/24", Target: TargetTunnel})
	applied := inPlace(rules)

	cases := []struct {
		name string
		conn RulesConnection
		rs   RoutingState
		want map[string][2]string // id -> state, reason
	}{
		{"connection up; half of t1 goes directly by d1", up, applied, map[string][2]string{
			"t1": {"partly", ""}, "t2": {"active", ""}, "t3": {"active", ""}, "d1": {"active", ""}, "n1": {"pending", ""}}},
		{"connection down: through rules blocked, direct still works", down, applied, map[string][2]string{
			"t2": {"blocked", BlockedConnectionDown}, "t1": {"partly", ""}, "d1": {"active", ""}, "n1": {"pending", ""}}},
		{"no connection chosen", none, applied, map[string][2]string{
			"t2": {"blocked", BlockedNoConnection}, "d1": {"active", ""}}},
		{"a work VPN without a default route refuses other addresses", work, applied, map[string][2]string{
			"t3": {"blocked", BlockedOutsideNetworks}, "t2": {"partly", ""}}},
		{"never applied", up, RoutingState{}, map[string][2]string{
			"t1": {"applying", ""}, "d1": {"applying", ""}, "n1": {"pending", ""}}},
		// A userspace engine: running, nothing routed into it, marked traffic refused.
		{"device refuses routing into the connection: said once, rules show the kernel's answer",
			RulesConnection{NodeID: "n", State: ConnectionUp},
			RoutingState{Marked: true, Applied: rules, Refusal: "no interface"}, map[string][2]string{
				"t2": {"blocked", BlockedRefusal}, "d1": {"active", ""}, "n1": {"pending", ""}}},
		// The marking table gone: nothing is marked, and the rules through
		// the connection show the leak rather than a verdict.
		// No rule decides anything then: t1's direct exception is no reason.
		{"marking gone: through rules go directly, said once above", up,
			RoutingState{Applied: rules, Err: "the marking table is not loaded"}, map[string][2]string{
				"t1": {"overridden", ""}, "t2": {"overridden", ""}, "d1": {"active", ""}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			st := EvaluateRules(rules, c.conn, c.rs, device(c.conn))
			got := states(st)
			for id, w := range c.want {
				if string(got[id].State) != w[0] || got[id].Reason != w[1] {
					t.Errorf("%s: state=%q reason=%q, want %q %q", id, got[id].State, got[id].Reason, w[0], w[1])
				}
			}
			if !c.rs.Marked && c.rs.Applied != nil {
				if o := got["d1"].Overrides; o != nil {
					t.Errorf("nothing is marked, yet d1 overrides %v", o)
				}
			}
			if st.Connection.State != c.conn.State || st.Refusal != c.rs.Refusal || st.Error != c.rs.Err {
				t.Errorf("connection/refusal not passed through: %+v", st)
			}
		})
	}
}

// The paths name the addresses asked about, where each went, and the rule
// that decided it when another one did.
func TestEvaluateRulesPaths(t *testing.T) {
	up := RulesConnection{State: ConnectionUp, Networks: []string{"0.0.0.0/0"}}
	got := states(EvaluateRules(sampleRules(), up, inPlace(sampleRules()), device(up)))["t1"]
	want := []struct {
		addr string
		via  ProbeVia
		rule string
	}{
		{"198.51.100.1", ProbeViaConnection, ""},
		{"198.51.100.128", ProbeViaDirect, "d1"},
		{"198.51.100.254", ProbeViaDirect, "d1"},
	}
	if len(got.Paths) != len(want) {
		t.Fatalf("paths %+v", got.Paths)
	}
	for i, w := range want {
		p := got.Paths[i]
		rule := ""
		if p.Rule != nil {
			rule = p.Rule.ID
		}
		if p.Address != w.addr || p.Via != w.via || rule != w.rule {
			t.Errorf("path %d: %s %s by %q, want %s %s by %q", i, p.Address, p.Via, rule, w.addr, w.via, w.rule)
		}
	}
}

// Saving a rule does not apply it: until it is applied, the rule is not
// "active", and a deleted rule that still acts is reported.
func TestEvaluateRulesAgainstTheAppliedSet(t *testing.T) {
	up := RulesConnection{State: ConnectionUp, Networks: []string{"0.0.0.0/0"}}
	applied := sampleRules()[:2]
	saved := append(sampleRules()[:1], RouteRule{ID: "new", Kind: RuleSubnet, Value: "203.0.113.0/24", Target: TargetTunnel})
	st := EvaluateRules(saved, up, inPlace(applied), device(up))
	got := states(st)
	if got["t1"].State != RuleActive || got["new"].State != RuleApplying {
		t.Errorf("t1=%s new=%s, want active/applying", got["t1"].State, got["new"].State)
	}
	if !st.Unapplied {
		t.Error("t2 deleted but still in place: must be reported as unapplied")
	}
	if st := EvaluateRules(applied, up, inPlace(applied), device(up)); st.Unapplied {
		t.Error("the same set reported as unapplied")
	}
	// A changed target is a different rule.
	changed := []RouteRule{{ID: "t1", Kind: RuleSubnet, Value: "198.51.100.0/24", Target: TargetDirect}}
	if got := states(EvaluateRules(changed, up, inPlace(applied), device(up))); got["t1"].State != RuleApplying {
		t.Errorf("a rule whose target changed reads %s", got["t1"].State)
	}
}

func TestEvaluateRulesOverrides(t *testing.T) {
	up := RulesConnection{State: ConnectionUp, Networks: []string{"0.0.0.0/0"}}
	got := states(EvaluateRules(sampleRules(), up, inPlace(sampleRules()), device(up)))
	if !slices.Equal(got["d1"].Overrides, []string{"t1"}) {
		t.Errorf("d1 overrides %v", got["d1"].Overrides)
	}
	// A rule through the connection inside a direct one goes directly.
	inside := []RouteRule{
		{ID: "t", Kind: RuleSubnet, Value: "192.0.2.128/25", Target: TargetTunnel},
		{ID: "d", Kind: RuleSubnet, Value: "192.0.2.0/24", Target: TargetDirect},
	}
	got = states(EvaluateRules(inside, up, inPlace(inside), device(up)))
	if got["t"].State != RuleOverridden || got["t"].Reason != OverriddenByRule || got["t"].Paths[0].Rule.ID != "d" {
		t.Errorf("a rule covered by a direct one: %+v", got["t"])
	}
	// Two direct halves together take all of it.
	halves := []RouteRule{
		{ID: "t", Kind: RuleSubnet, Value: "192.0.2.0/24", Target: TargetTunnel},
		{ID: "lo", Kind: RuleSubnet, Value: "192.0.2.0/25", Target: TargetDirect},
		{ID: "hi", Kind: RuleSubnet, Value: "192.0.2.128/25", Target: TargetDirect},
	}
	if got := states(EvaluateRules(halves, up, inPlace(halves), device(up))); got["t"].State != RuleOverridden {
		t.Errorf("two halves take the rule: %+v", got["t"])
	}
	if empty := EvaluateRules(nil, RulesConnection{}, RoutingState{}, nil); empty.Rules == nil {
		t.Error("no rules must be an empty list")
	}
}

// IDs in the set in place may have been given to other rules since (a rule
// deleted, another added): the status names rules by their saved IDs.
func TestEvaluateRulesNamesRulesByTheirSavedIDs(t *testing.T) {
	up := RulesConnection{State: ConnectionUp, Networks: []string{"0.0.0.0/0"}}
	applied := []RouteRule{
		{ID: "rule-1", Kind: RuleSubnet, Value: "192.0.2.0/24", Target: TargetTunnel},
		{ID: "rule-2", Kind: RuleSubnet, Value: "192.0.2.0/25", Target: TargetDirect},
	}
	saved := []RouteRule{
		{ID: "rule-2", Kind: RuleSubnet, Value: "192.0.2.0/24", Target: TargetTunnel},
		{ID: "rule-1", Kind: RuleSubnet, Value: "192.0.2.0/25", Target: TargetDirect},
	}
	got := states(EvaluateRules(saved, up, inPlace(applied), device(up)))
	if !slices.Equal(got["rule-1"].Overrides, []string{"rule-2"}) {
		t.Errorf("the direct rule overrides %v, want its saved neighbour rule-2", got["rule-1"].Overrides)
	}
	if p := got["rule-2"].Paths[0]; p.Rule == nil || p.Rule.ID != "rule-1" {
		t.Errorf("the first address is decided by %+v, want rule-1", p.Rule)
	}
}

func TestMatchRule(t *testing.T) {
	cases := map[string]string{
		"198.51.100.10":  "t1", // through the connection
		"198.51.100.200": "d1", // the direct exception wins
		"192.0.2.1":      "t2",
		"203.0.113.8":    "",
		"10.0.0.1":       "",
	}
	for a, want := range cases {
		r := MatchRule(netip.MustParseAddr(a), sampleRules())
		got := ""
		if r != nil {
			got = r.ID
		}
		if got != want {
			t.Errorf("%s matched %q, want %q", a, got, want)
		}
	}
}

// Overlaps are judged in the set on the device: a direct rule saved and not
// applied overrides nothing yet.
func TestOverlapsGoByTheAppliedSet(t *testing.T) {
	down := RulesConnection{State: ConnectionDown}
	tun := RouteRule{ID: "t", Kind: RuleSubnet, Value: "192.0.2.0/24", Target: TargetTunnel}
	dir := RouteRule{ID: "d", Kind: RuleSubnet, Value: "192.0.2.0/24", Target: TargetDirect}
	got := states(EvaluateRules([]RouteRule{tun, dir}, down, inPlace([]RouteRule{tun}), device(down)))
	if got["t"].State != RuleBlocked || got["d"].State != RuleApplying {
		t.Errorf("unapplied direct rule changed the applied one: t=%+v d=%+v", got["t"], got["d"])
	}
	// A rule through the connection saved and not applied is not overridden
	// yet: the direct rule in place carves nothing out of it.
	got = states(EvaluateRules([]RouteRule{tun, dir}, down, inPlace([]RouteRule{dir}), device(down)))
	if got["d"].Overrides != nil {
		t.Errorf("the direct rule overrides an unapplied one: %v", got["d"].Overrides)
	}
	// Deleted but still in place: it still overrides, and has no saved ID.
	got = states(EvaluateRules([]RouteRule{tun}, down, inPlace([]RouteRule{tun, dir}), device(down)))
	if got["t"].State != RuleOverridden || got["t"].Paths[0].Rule == nil || got["t"].Paths[0].Rule.ID != "" {
		t.Errorf("a direct rule still in place overrides: t=%+v", got["t"])
	}
}

// A direct rule for the connection's own networks does not go directly: they
// reach the LAN without a rule, ahead of the uplink's default route.
func TestDirectInsideTheConnectionsNetworks(t *testing.T) {
	work := RulesConnection{State: ConnectionUp, Networks: []string{"10.0.0.0/9", "0.0.0.0/0"}}
	rules := []RouteRule{
		{ID: "in", Kind: RuleSubnet, Value: "10.1.0.0/16", Target: TargetDirect},
		{ID: "part", Kind: RuleSubnet, Value: "10.0.0.0/8", Target: TargetDirect},
		{ID: "out", Kind: RuleSubnet, Value: "203.0.113.0/24", Target: TargetDirect},
	}
	got := states(EvaluateRules(rules, work, inPlace(rules), device(work)))
	if got["in"].State != RuleOverridden || got["in"].Reason != InsideConnectionNetworks {
		t.Errorf("in: %+v", got["in"])
	}
	if got["part"].State != RulePartly {
		t.Errorf("part: %+v", got["part"])
	}
	if got["out"].State != RuleActive || got["out"].Reason != "" {
		t.Errorf("out: %+v", got["out"])
	}
	// Another direct rule around it treats its addresses the same way: the
	// reason is still the connection's networks, not the other rule.
	nested := []RouteRule{
		{ID: "outer", Kind: RuleSubnet, Value: "10.0.0.0/9", Target: TargetDirect},
		{ID: "inner", Kind: RuleSubnet, Value: "10.1.0.0/16", Target: TargetDirect},
	}
	got = states(EvaluateRules(nested, work, inPlace(nested), device(work)))
	if got["inner"].State != RuleOverridden || got["inner"].Reason != InsideConnectionNetworks || got["inner"].Paths[0].Rule != nil {
		t.Errorf("inner: %+v", got["inner"])
	}
}

// "Everything through the connection" is active: the addresses asked about
// are not ones the kernel answers from its local table before any rule.
func TestEverythingThroughTheConnection(t *testing.T) {
	up := RulesConnection{State: ConnectionUp, Networks: []string{"0.0.0.0/0", "::/0"}}
	rules := []RouteRule{
		{ID: "v4", Kind: RuleSubnet, Value: "0.0.0.0/0", Target: TargetTunnel},
		{ID: "v6", Kind: RuleSubnet, Value: "::/0", Target: TargetTunnel},
		{ID: "lo", Kind: RuleSubnet, Value: "127.0.0.0/8", Target: TargetTunnel},
	}
	local := func(a netip.Addr, marked bool) (ProbeVia, error) {
		for _, r := range reserved {
			if r.Contains(a) {
				return ProbeViaDirect, nil // lo, or the LAN for multicast
			}
		}
		return device(up)(a, marked)
	}
	got := states(EvaluateRules(rules, up, inPlace(rules), local))
	if got["v4"].State != RuleActive || got["v6"].State != RuleActive {
		t.Errorf("v4=%+v v6=%+v", got["v4"], got["v6"])
	}
	if got["lo"].State != RuleRefused {
		t.Errorf("a rule for loopback only: %+v", got["lo"])
	}
}

// Reasons are the device's facts, not guesses: a running exit connection that
// still refuses gets no reason; addresses that none goes the way asked and no
// rule decided read overridden without one.
func TestBlockedAndOverriddenReasons(t *testing.T) {
	up := RulesConnection{State: ConnectionUp, Networks: []string{"0.0.0.0/0"}}
	r := []RouteRule{{ID: "t", Kind: RuleSubnet, Value: "192.0.2.0/24", Target: TargetTunnel}}
	refuse := func(netip.Addr, bool) (ProbeVia, error) { return ProbeViaBlocked, nil }
	if got := states(EvaluateRules(r, up, inPlace(r), refuse))["t"]; got.State != RuleBlocked || got.Reason != "" {
		t.Errorf("refused inside the exit's networks: %+v", got)
	}
	direct := func(netip.Addr, bool) (ProbeVia, error) { return ProbeViaDirect, nil }
	if got := states(EvaluateRules(r, up, inPlace(r), direct))["t"]; got.State != RuleOverridden || got.Reason != "" {
		t.Errorf("marked and still direct: %+v", got)
	}
}

// A failed apply leaves the set before it in place (nft is atomic): those
// rules still act, the new ones are not applied and say why.
func TestApplyErrorKeepsTheSetInPlace(t *testing.T) {
	up := RulesConnection{State: ConnectionUp, Networks: []string{"0.0.0.0/0"}}
	old := sampleRules()[:1]
	saved := append(sampleRules()[:1], RouteRule{ID: "new", Kind: RuleSubnet, Value: "203.0.113.0/24", Target: TargetTunnel})
	st := EvaluateRules(saved, up, RoutingState{Marked: true, Applied: old, ApplyErr: "nft busy"}, device(up))
	got := states(st)
	if got["t1"].State != RuleActive || got["new"].State != RuleApplying || got["new"].Reason != "nft busy" || st.ApplyError != "nft busy" {
		t.Errorf("t1=%+v new=%+v applyError=%q", got["t1"], got["new"], st.ApplyError)
	}
}

// When the device cannot answer, the rule says so instead of guessing.
func TestEvaluateRulesWithoutAnAnswer(t *testing.T) {
	up := RulesConnection{State: ConnectionUp}
	fail := func(netip.Addr, bool) (ProbeVia, error) { return "", errors.New("netlink: permission denied") }
	got := states(EvaluateRules(sampleRules(), up, inPlace(sampleRules()), fail))
	if got["t1"].State != RuleRefused || got["t1"].Reason != "netlink: permission denied" {
		t.Errorf("t1: %+v", got["t1"])
	}
	got = states(EvaluateRules(sampleRules(), up, inPlace(sampleRules()), nil))
	if got["d1"].State != RuleRefused {
		t.Errorf("no lookup: %+v", got["d1"])
	}
}

// The whole address space has no documentation range in it: the samples of
// /0 and /1 are where the kernel is asked, not addresses anybody owns.
func TestSampleAddrs(t *testing.T) {
	cases := map[string][]string{
		"192.0.2.0/24":    {"192.0.2.1", "192.0.2.128", "192.0.2.254"},
		"192.0.2.77/24":   {"192.0.2.1", "192.0.2.128", "192.0.2.254"},
		"0.0.0.0/0":       {"1.0.0.0", "128.0.0.0", "223.255.255.255"},
		"0.0.0.0/1":       {"1.0.0.0", "64.0.0.0", "126.255.255.255"},
		"::/0":            {"100::", "8000::", "feff:ffff:ffff:ffff:ffff:ffff:ffff:ffff"},
		"::/1":            {"100::", "4000::", "7fff:ffff:ffff:ffff:ffff:ffff:ffff:fffe"},
		"8000::/1":        {"8000::1", "c000::", "feff:ffff:ffff:ffff:ffff:ffff:ffff:ffff"},
		"127.0.0.0/8":     nil,
		"224.0.0.0/4":     nil,
		"fe80::/10":       nil,
		"203.0.113.8/30":  {"203.0.113.9", "203.0.113.10"},
		"203.0.113.8/31":  {"203.0.113.8", "203.0.113.9"},
		"203.0.113.8/32":  {"203.0.113.8"},
		"2001:db8::/32":   {"2001:db8::1", "2001:db8:8000::", "2001:db8:ffff:ffff:ffff:ffff:ffff:fffe"},
		"2001:db8::1/128": {"2001:db8::1"},
	}
	for p, want := range cases {
		var got []string
		for _, a := range sampleAddrs(netip.MustParsePrefix(p)) {
			got = append(got, a.String())
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: %v, want %v", p, got, want)
		}
	}
}
