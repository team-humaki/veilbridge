package openwrt

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/veilbridge-os/veilbridge/internal/config"
	"github.com/veilbridge-os/veilbridge/internal/core"
	"github.com/veilbridge-os/veilbridge/internal/routing"
)

var probeRules = []core.RouteRule{
	{ID: "t1", Kind: core.RuleSubnet, Value: "192.0.2.0/24", Target: core.TargetTunnel},
	{ID: "d1", Kind: core.RuleSubnet, Value: "192.0.2.128/25", Target: core.TargetDirect},
}

// fakeKernel answers route lookups the way the kernel does with the tunnel's
// rules in place: marked traffic takes the tunnel while it is up and is
// refused while it is down; unmarked traffic leaves by the uplink.
type fakeKernel struct {
	tunnelUp bool
	// noRoute: no route at all for unmarked traffic (no IPv6 upstream).
	noRoute bool
	node    string
	marks   []int
	// queries are the lookups asked, for checking what they carried.
	queries  []routeQuery
	dialErr  error
	dialMark int
	// lan is the local network's side the lookups ask from.
	lan *lanSide
	// tunnelReads counts how often the connection was looked up.
	tunnelReads int
	// own is an address assigned to the router; the zero value is none.
	own netip.Addr
}

const (
	fakeWAN = 2
	fakeTun = 9
	fakeLAN = 4
)

func (k *fakeKernel) prober() *routeProber {
	p := newRouteProber()
	// Never the machine's own interfaces: the test says which address is the
	// router's.
	p.own = func(a netip.Addr) bool { return k.own.IsValid() && a == k.own }
	p.route = func(q routeQuery) (int, error) {
		k.marks = append(k.marks, q.mark)
		k.queries = append(k.queries, q)
		if k.noRoute && q.mark == 0 {
			return 0, syscall.ENETUNREACH
		}
		if q.mark == tunnelMarkValue {
			if !k.tunnelUp {
				return 0, syscall.ENETUNREACH
			}
			return fakeTun, nil
		}
		return fakeWAN, nil
	}
	p.ifIndex = func(name string) (int, error) {
		if name == "awg0" {
			return fakeTun, nil
		}
		return 0, errors.New("no such interface")
	}
	p.ifName = func(i int) string { return map[int]string{fakeWAN: "wan", fakeTun: "awg0"}[i] }
	p.ingress = func(string) (lanSide, bool) {
		if k.lan == nil {
			return lanSide{}, false
		}
		return *k.lan, true
	}
	p.tunnel = func() (string, string, string) {
		k.tunnelReads++
		if k.tunnelUp {
			return "awg0", k.node, "Амстердам-1"
		}
		return "", "", ""
	}
	p.dial = func(_ context.Context, _ netip.AddrPort, mark int) error {
		k.dialMark = mark
		return k.dialErr
	}
	p.egressTunnel = func() string { return "203.0.113.20" }
	p.egressDirect = func() string { return "198.51.100.1" }
	p.resolve = func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("2001:db8::5"), netip.MustParseAddr("192.0.2.5")}, nil
	}
	return p
}

func TestProbeThroughTheConnection(t *testing.T) {
	k := &fakeKernel{tunnelUp: true}
	got, err := k.prober().Probe("192.0.2.10", 0, probeRules, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got.Via != core.ProbeViaConnection || got.Connection != "Амстердам-1" || got.EgressIP != "203.0.113.20" {
		t.Errorf("got %+v, want through Амстердам-1 with its exit", got)
	}
	if got.Rule == nil || got.Rule.ID != "t1" || got.Port != 443 || !got.Answered {
		t.Errorf("rule/port/answer: %+v", got)
	}
	// The probe is marked exactly as the rule marks the devices' traffic,
	// both for the route lookup and for the connection attempt.
	if k.marks[0] != tunnelMarkValue || k.dialMark != tunnelMarkValue {
		t.Errorf("marks %v / %d, want the tunnel mark", k.marks, k.dialMark)
	}
}

func TestProbeDirectExceptionIsNotMarked(t *testing.T) {
	k := &fakeKernel{tunnelUp: true}
	got, err := k.prober().Probe("192.0.2.200", 80, probeRules, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got.Via != core.ProbeViaDirect || got.Rule.ID != "d1" || got.EgressIP != "198.51.100.1" || got.Port != 80 {
		t.Errorf("got %+v, want direct by d1", got)
	}
	if k.marks[0] != 0 || k.dialMark != 0 {
		t.Errorf("a direct rule must not mark the probe: %v / %d", k.marks, k.dialMark)
	}
}

func TestProbeBlockedWhileTheConnectionIsDown(t *testing.T) {
	k := &fakeKernel{tunnelUp: false}
	got, err := k.prober().Probe("192.0.2.10", 0, probeRules, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got.Via != core.ProbeViaBlocked || got.Answered || got.EgressIP != "" {
		t.Errorf("got %+v, want blocked: the refusal, not a leak", got)
	}
}

func TestProbeNoRuleGoesDirect(t *testing.T) {
	k := &fakeKernel{tunnelUp: true}
	got, err := k.prober().Probe("203.0.113.9", 0, probeRules, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got.Via != core.ProbeViaDirect || got.Rule != nil {
		t.Errorf("got %+v", got)
	}
}

func TestProbeAnswers(t *testing.T) {
	cases := []struct {
		name     string
		err      error
		answered bool
	}{
		{"connected", nil, true},
		{"refused is an answer", fmt.Errorf("dial tcp: %w", syscall.ECONNREFUSED), true},
		{"silence", context.DeadlineExceeded, false},
		// A router further on saying "host unreachable" is not our refusal:
		// the kernel still has a route.
		{"unreachable far away", fmt.Errorf("dial tcp: %w", syscall.EHOSTUNREACH), false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			k := &fakeKernel{tunnelUp: true, dialErr: c.err}
			got, err := k.prober().Probe("192.0.2.10", 0, probeRules, nil)
			if err != nil {
				t.Fatal(err)
			}
			if got.Answered != c.answered || got.Via != core.ProbeViaConnection {
				t.Errorf("answered=%v via=%s, want %v via connection", got.Answered, got.Via, c.answered)
			}
		})
	}
}

func TestProbeConnectionDropsDuringTheAttempt(t *testing.T) {
	k := &fakeKernel{tunnelUp: true}
	p := k.prober()
	p.dial = func(context.Context, netip.AddrPort, int) error {
		k.tunnelUp = false
		return fmt.Errorf("dial tcp: %w", syscall.ENETUNREACH)
	}
	got, err := p.Probe("192.0.2.10", 0, probeRules, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got.Via != core.ProbeViaBlocked || got.Connection != "" {
		t.Errorf("got %+v, want blocked", got)
	}
}

func TestProbeResolvesNamesIPv4First(t *testing.T) {
	k := &fakeKernel{tunnelUp: true}
	got, err := k.prober().Probe("work.example", 0, probeRules, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got.Address != "192.0.2.5" || got.Target != "work.example" || got.Via != core.ProbeViaConnection {
		t.Errorf("got %+v", got)
	}
}

func TestProbeRejectsBadInput(t *testing.T) {
	p := (&fakeKernel{}).prober()
	for _, c := range []struct {
		target string
		port   int
	}{{"", 0}, {"a b", 0}, {"$(reboot)", 0}, {"192.0.2.1", 70000}, {"192.0.2.1", -1}} {
		if _, err := p.Probe(c.target, c.port, probeRules, nil); err == nil {
			t.Errorf("%q:%d accepted", c.target, c.port)
		}
	}
	p.resolve = func(context.Context, string) ([]netip.Addr, error) { return nil, errors.New("no such host") }
	if _, err := p.Probe("nowhere.example", 0, probeRules, nil); err == nil || !strings.Contains(err.Error(), "resolve") {
		t.Errorf("unresolvable name: %v", err)
	}
}

func TestProbeLatency(t *testing.T) {
	k := &fakeKernel{tunnelUp: true}
	p := k.prober()
	t0 := time.Unix(100, 0)
	calls := 0
	p.now = func() time.Time { calls++; return t0.Add(time.Duration(calls-1) * 48 * time.Millisecond) }
	got, _ := p.Probe("192.0.2.10", 0, probeRules, nil)
	if got.LatencyMs != 48 {
		t.Errorf("latency %d, want 48", got.LatencyMs)
	}
}

func newStatusRouting(t *testing.T, rules []core.RouteRule) *routingManager {
	t.Helper()
	store := config.NewStore(filepath.Join(t.TempDir(), "config.json"))
	r := newRoutingManager(store)
	if err := r.SetRules(rules); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestRoutingStatus(t *testing.T) {
	up := core.RulesConnection{NodeID: "n", Name: "Амстердам-1", State: core.ConnectionUp, HandshakeAgeSec: 11, Networks: []string{"0.0.0.0/0"}}
	cases := []struct {
		name    string
		applied []core.RouteRule
		lastErr error
		verify  error
		refusal error
		// noTunnel: no interface takes marked traffic (a userspace engine).
		noTunnel bool
		marking  error
		want     core.RuleState
		reason   string
		refuse   bool
		problem  string
	}{
		{name: "in place, connection up", applied: probeRules[:1], want: core.RuleActive},
		{name: "saved, never applied", want: core.RuleApplying},
		{name: "saved, a different set applied", applied: probeRules[1:], want: core.RuleApplying},
		{name: "no lan zone, never applied", lastErr: errNoLANZone, want: core.RuleApplying, refuse: true},
		// The zone went after a set was applied: that set still marks.
		{name: "no lan zone since the last apply", applied: probeRules[:1], lastErr: errNoLANZone, want: core.RuleActive},
		{name: "userspace engine", applied: probeRules[:1], refusal: errNoInterface, noTunnel: true, want: core.RuleBlocked, reason: core.BlockedRefusal, refuse: true},
		// The engine's refusal does not hide why the last apply failed.
		{name: "userspace engine and no lan zone, nothing applied: both said", refusal: errNoInterface, noTunnel: true, lastErr: errNoLANZone, want: core.RuleApplying, reason: errNoLANZone.Error(), refuse: true},
		{name: "userspace engine, a later apply failed", applied: probeRules[:1], refusal: errNoInterface, noTunnel: true, lastErr: errors.New("nft busy"), want: core.RuleBlocked, reason: core.BlockedRefusal, refuse: true},
		// What is wrong is said once; the rule shows what the kernel does.
		{name: "the connection's rules gone since", applied: probeRules[:1], verify: errors.New("rules gone"), want: core.RuleActive, problem: "rules gone"},
		{name: "the marking gone since: nothing is marked", applied: probeRules[:1], marking: errors.New("no table"), want: core.RuleOverridden, problem: "no table"},
		// nft loads atomically: the set applied before still acts.
		{name: "a later apply failed", applied: probeRules[:1], lastErr: errors.New("nft busy"), want: core.RuleActive},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := newStatusRouting(t, probeRules[:1])
			r.probe = (&fakeKernel{tunnelUp: !c.noTunnel}).prober()
			r.applied, r.lastErr = c.applied, c.lastErr
			r.verify = func() error { return c.verify }
			r.marking = func() error { return c.marking }
			r.refusal = func() error { return c.refusal }
			r.conn = func() core.RulesConnection { return up }
			st, err := r.Status()
			if err != nil {
				t.Fatal(err)
			}
			got := st.Rules[0]
			if got.State != c.want || got.Reason != c.reason {
				t.Errorf("state=%s reason=%q, want %s %q", got.State, got.Reason, c.want, c.reason)
			}
			if (st.Refusal != "") != c.refuse {
				t.Errorf("refusal %q", st.Refusal)
			}
			if st.Error != c.problem {
				t.Errorf("error %q, want %q", st.Error, c.problem)
			}
			if c.lastErr != nil && !(errors.Is(c.lastErr, errNoLANZone) && c.applied == nil && c.refusal == nil) && st.ApplyError != c.lastErr.Error() {
				t.Errorf("applyError %q", st.ApplyError)
			}
			if st.Connection.Name != up.Name {
				t.Errorf("connection %+v", st.Connection)
			}
		})
	}
}

// Apply records what it put in place, so the status and the probe go by the
// set on the device and not by what is saved.
func TestApplyRecordsWhatIsInPlace(t *testing.T) {
	r := newStatusRouting(t, probeRules[:1])
	r.ensure = func() error { return errors.New("ip: busy") }
	if err := r.Apply(); err == nil {
		t.Fatal("apply with the rules missing must fail")
	}
	if r.applied != nil || r.lastErr == nil {
		t.Errorf("applied=%v lastErr=%v after a failed apply", r.applied, r.lastErr)
	}
	st, _ := r.Status()
	if got := st.Rules[0]; got.State != core.RuleApplying || !strings.Contains(got.Reason, "ip: busy") || st.ApplyError == "" {
		t.Errorf("never applied, apply failed: %+v / %q", got, st.ApplyError)
	}
}

// The probe marks by the rules in place: a rule saved and not applied marks
// nothing on the device, so the probe must not mark for it either.
func TestProbeGoesByTheRulesInPlace(t *testing.T) {
	k := &fakeKernel{tunnelUp: true}
	r := newStatusRouting(t, probeRules[:1])
	r.probe = k.prober()
	got, err := r.Probe("192.0.2.10", 0)
	if err != nil {
		t.Fatal(err)
	}
	if got.Via != core.ProbeViaDirect || got.Rule != nil {
		t.Errorf("unapplied rule: got %+v, want direct with no rule", got)
	}
	r.applied = probeRules[:1]
	if got, _ = r.Probe("192.0.2.10", 0); got.Via != core.ProbeViaConnection {
		t.Errorf("applied rule: got %+v", got)
	}
	// The marking table is gone: the devices' traffic carries no mark.
	r.marking = func() error { return errors.New("no table") }
	if got, _ = r.Probe("192.0.2.10", 0); got.Via != core.ProbeViaDirect || got.Rule != nil {
		t.Errorf("no marking table: got %+v", got)
	}
	// The tunnel's routing failed its check (a hold left behind) but the
	// marks are still put on: the probe marks too, and the kernel's refusal
	// is what it reports, not a direct path the devices do not get.
	r.marking = nil
	r.verify = func() error { return errors.New("hold in place") }
	k.tunnelUp = false
	if got, _ = r.Probe("192.0.2.10", 0); got.Via != core.ProbeViaBlocked {
		t.Errorf("hold in place: got %+v, want blocked", got)
	}
}

// The connection is described by facts: chosen or not, running or not, when
// it last heard its server. Whether it carries a rule's traffic is the
// kernel's answer per rule, not a verdict from these.
func TestRulesConnection(t *testing.T) {
	cases := []struct {
		name      string
		activate  bool
		chosen    bool
		handshake int
		want      core.ConnectionState
	}{
		{name: "none chosen", want: core.ConnectionNone},
		{name: "chosen, not up yet", chosen: true, want: core.ConnectionDown},
		{name: "up, fresh handshake", activate: true, handshake: 11, want: core.ConnectionUp},
		{name: "up, stale handshake", activate: true, handshake: 600, want: core.ConnectionUp},
		{name: "up, never shook hands", activate: true, handshake: -1, want: core.ConnectionUp},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			eng := &fakeEngine{handshake: c.handshake}
			m, store := newTestVPN(t, eng)
			id := activateSample(t, m)
			if c.activate {
				if err := m.Activate(id); err != nil {
					t.Fatal(err)
				}
			}
			if c.chosen {
				_ = store.Update(func(d *config.Document) error { d.Settings.ActiveNodeID = id; return nil })
			}
			got := m.rulesConnection()
			if got.State != c.want {
				t.Errorf("state %s, want %s (%+v)", got.State, c.want, got)
			}
			if c.want != core.ConnectionNone && (got.NodeID != id || got.Name == "") {
				t.Errorf("connection not named: %+v", got)
			}
			wantAge := int64(-1)
			if c.activate {
				wantAge = int64(c.handshake)
			}
			if got.HandshakeAgeSec != wantAge {
				t.Errorf("handshake age %d, want %d", got.HandshakeAgeSec, wantAge)
			}
			if len(got.Networks) != 0 {
				t.Errorf("a userspace engine routes nothing, got networks %v", got.Networks)
			}
		})
	}
}

// The check that the marking table is loaded runs a program the adapter is
// allowed to run: first written with a bare "nft", it was refused on the VM
// and every rule read as refused, while a fake runner accepted it.
func TestNFTTableCheckUsesAnAllowedProgram(t *testing.T) {
	var name string
	var args []string
	run := func(_ context.Context, n string, a ...string) ([]byte, error) {
		name, args = n, a
		return nil, nil
	}
	if err := nftTableInPlace(run); err != nil {
		t.Fatal(err)
	}
	if !allowedCommands[name] {
		t.Errorf("%q is not in the allow-list", name)
	}
	if strings.Join(args, " ") != "-t list table inet veilbridge" {
		t.Errorf("args %q", args)
	}
	fail := func(context.Context, string, ...string) ([]byte, error) {
		return nil, errors.New("No such file or directory")
	}
	if err := nftTableInPlace(fail); err == nil {
		t.Error("a missing table verified")
	}
}

// The connection's public address is measured once a minute, not on every
// probe: each measurement is a request through the tunnel.
func TestProbeKeepsTheExitAddressForAMinute(t *testing.T) {
	k := &fakeKernel{tunnelUp: true}
	p := k.prober()
	asked := 0
	p.egressTunnel = func() string { asked++; return fmt.Sprintf("203.0.113.%d", asked) }
	k.node = "node-a"
	clock := time.Unix(100, 0)
	p.now = func() time.Time { return clock }
	a, _ := p.Probe("192.0.2.10", 0, probeRules, nil)
	b, _ := p.Probe("192.0.2.11", 0, probeRules, nil)
	if asked != 1 || a.EgressIP != b.EgressIP {
		t.Errorf("asked %d times, exits %s / %s", asked, a.EgressIP, b.EgressIP)
	}
	clock = clock.Add(egressTTL)
	c, _ := p.Probe("192.0.2.10", 0, probeRules, nil)
	if asked != 2 || c.EgressIP != "203.0.113.2" {
		t.Errorf("after a minute: asked %d, exit %s", asked, c.EgressIP)
	}
}

// The status asks the kernel about each rule's addresses, marked the way the
// rules in place mark them: the direct exception's addresses unmarked, the
// rest of the rule marked. With the connection down, the marked part is
// refused and the exception still goes directly.
func TestRoutingStatusAsksTheKernel(t *testing.T) {
	k := &fakeKernel{tunnelUp: true}
	r := newStatusRouting(t, probeRules)
	r.probe = k.prober()
	r.applied = probeRules
	conn := core.RulesConnection{NodeID: "n", State: core.ConnectionUp}
	r.conn = func() core.RulesConnection { return conn }
	st, err := r.Status()
	if err != nil {
		t.Fatal(err)
	}
	t1 := st.Rules[0]
	if t1.State != core.RulePartly || len(t1.Paths) != 3 ||
		t1.Paths[0].Via != core.ProbeViaConnection || t1.Paths[2].Via != core.ProbeViaDirect {
		t.Fatalf("rule with a direct exception: %+v", t1)
	}
	if !slices.Equal(k.marks, []int{tunnelMarkValue, 0, 0, 0, 0, 0}) {
		t.Errorf("marks asked %v: the exception's addresses must go unmarked", k.marks)
	}
	k.tunnelUp, conn.State = false, core.ConnectionDown
	st, _ = r.Status()
	if t1 = st.Rules[0]; t1.State != core.RulePartly || t1.Paths[0].Via != core.ProbeViaBlocked {
		t.Errorf("connection down: %+v", t1)
	}
	r.applied = probeRules[:1]
	_ = r.SetRules(probeRules[:1])
	st, _ = r.Status()
	if t1 = st.Rules[0]; t1.State != core.RuleBlocked || t1.Reason != core.BlockedConnectionDown {
		t.Errorf("connection down, no exception: %+v", t1)
	}
}

func TestProbeNoRouteIsNotABlock(t *testing.T) {
	k := &fakeKernel{tunnelUp: true, noRoute: true}
	got, err := k.prober().Probe("2001:db8::1", 0, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got.Via != core.ProbeViaDirect || got.Answered || !got.NoRoute {
		t.Errorf("no route without a rule: %+v, want direct, no answer, marked as no route", got)
	}
}

// Every node's interface is awg0: the exit address is kept per node, so
// switching nodes shows the new server's address at once.
func TestProbeExitAddressIsKeptPerNode(t *testing.T) {
	k := &fakeKernel{tunnelUp: true, node: "node-a"}
	p := k.prober()
	asked := 0
	p.egressTunnel = func() string { asked++; return fmt.Sprintf("203.0.113.%d", asked) }
	a, _ := p.Probe("192.0.2.10", 0, probeRules, nil)
	k.node = "node-b"
	b, _ := p.Probe("192.0.2.10", 0, probeRules, nil)
	if asked != 2 || a.EgressIP == b.EgressIP {
		t.Errorf("after switching nodes: asked %d, exits %s / %s", asked, a.EgressIP, b.EgressIP)
	}
}

// One status reads the connection once, however many addresses it asks
// about, and asks as a device on the local network: from the interface the
// set in place marks, with a source on its network; a family the local
// network has no address in is asked as the router's own.
func TestRoutingStatusAsksAsADeviceOnTheLAN(t *testing.T) {
	k := &fakeKernel{tunnelUp: true, lan: &lanSide{index: fakeLAN, src4: netip.MustParseAddr("198.51.100.2")}}
	rules := append(probeRules, core.RouteRule{ID: "t6", Kind: core.RuleSubnet, Value: "2001:db8::/32", Target: core.TargetTunnel})
	r := newStatusRouting(t, rules)
	r.probe = k.prober()
	r.applied, r.ingress = rules, []string{"br-lan"}
	if _, err := r.Status(); err != nil {
		t.Fatal(err)
	}
	if k.tunnelReads != 1 {
		t.Errorf("the connection was read %d times for one status", k.tunnelReads)
	}
	for _, q := range k.queries {
		v4 := q.dst.Is4()
		if v4 && (q.iif != fakeLAN || q.src.String() != "198.51.100.2") || !v4 && q.iif != 0 {
			t.Errorf("lookup %+v", q)
		}
	}
	if len(k.queries) != 9 {
		t.Errorf("%d lookups, want 3 per rule", len(k.queries))
	}
}

// The probe names the rule by its saved ID: IDs are reused, and the set in
// place may hold an ID since given to another rule.
func TestProbeNamesTheRuleByItsSavedID(t *testing.T) {
	k := &fakeKernel{tunnelUp: true}
	applied := []core.RouteRule{{ID: "rule-1", Kind: core.RuleSubnet, Value: "192.0.2.0/24", Target: core.TargetTunnel}}
	saved := []core.RouteRule{
		{ID: "rule-1", Kind: core.RuleSubnet, Value: "198.51.100.0/24", Target: core.TargetTunnel},
		{ID: "rule-2", Kind: core.RuleSubnet, Value: "192.0.2.0/24", Target: core.TargetTunnel},
	}
	r := newStatusRouting(t, saved)
	r.probe = k.prober()
	r.applied = applied
	got, err := r.Probe("192.0.2.10", 0)
	if err != nil || got.Rule == nil || got.Rule.ID != "rule-2" {
		t.Errorf("probe rule %+v %v, want rule-2", got.Rule, err)
	}
	_ = r.SetRules(saved[:1]) // deleted, not applied: still acts, no ID
	if got, _ = r.Probe("192.0.2.10", 0); got.Rule == nil || got.Rule.ID != "" || got.Via != core.ProbeViaConnection {
		t.Errorf("deleted rule still in place: %+v", got)
	}
}

func TestStandIn(t *testing.T) {
	cases := []struct {
		prefix string
		own    []string
		want   string
	}{
		{"192.0.2.0/24", []string{"192.0.2.1"}, "192.0.2.2"},
		{"192.0.2.0/24", []string{"192.0.2.77"}, "192.0.2.1"},
		// Two addresses of the router on one network: neither is a device.
		{"192.0.2.0/24", []string{"192.0.2.1", "192.0.2.2"}, "192.0.2.3"},
		{"2001:db8:1::/64", []string{"2001:db8:1::1"}, "2001:db8:1::2"},
		{"192.0.2.0/31", []string{"192.0.2.0"}, ""},
		// A /30 with both hosts the router's: the broadcast is not a device.
		{"192.0.2.0/30", []string{"192.0.2.1", "192.0.2.2"}, ""},
	}
	for _, c := range cases {
		var own []netip.Addr
		for _, o := range c.own {
			own = append(own, netip.MustParseAddr(o))
		}
		got := standIn(netip.MustParsePrefix(c.prefix), own)
		if (c.want == "" && got.IsValid()) || (c.want != "" && got.String() != c.want) {
			t.Errorf("%s own %v: %v, want %q", c.prefix, c.own, got, c.want)
		}
	}
}

// A restarted panel takes back the set its previous run applied while that
// set's marking table is still loaded: the devices' traffic carries its
// marks until the next apply succeeds, and the status and the probe say so.
func TestRestartKeepsTheAppliedSet(t *testing.T) {
	path := filepath.Join(t.TempDir(), "routing.json")
	r := newStatusRouting(t, probeRules[:1])
	r.statePath = path
	r.lan = func() ([]string, error) { return []string{"br-lan"}, nil }
	r.load = func(context.Context, routing.Generator, []core.RouteRule) error { return nil }
	if err := r.Apply(); err != nil {
		t.Fatal(err)
	}
	// A failed apply keeps what the last good one wrote.
	r.load = func(context.Context, routing.Generator, []core.RouteRule) error { return errors.New("nft busy") }
	_ = r.SetRules(probeRules)
	_ = r.Apply()

	again := newStatusRouting(t, probeRules[:1])
	again.statePath = path
	again.marking = func() error { return nil }
	again.loadApplied()
	if len(again.applied) != 1 || again.applied[0].Value != probeRules[0].Value || len(again.ingress) != 1 {
		t.Fatalf("after a restart: applied %v ingress %v", again.applied, again.ingress)
	}
	// The table is gone (a reboot, a flush): nothing is taken back.
	gone := newStatusRouting(t, probeRules[:1])
	gone.statePath = path
	gone.marking = func() error { return errors.New("no table") }
	gone.loadApplied()
	if gone.applied != nil {
		t.Errorf("taken back without its table: %v", gone.applied)
	}
}

// The uplink's public address is the exit of a direct path only where the
// device's traffic leaves the way the router's own does.
func TestProbeDirectExitOnlyByTheUplink(t *testing.T) {
	k := &fakeKernel{tunnelUp: true, lan: &lanSide{index: fakeLAN, src4: netip.MustParseAddr("198.51.100.2")}}
	p := k.prober()
	inner := p.route
	p.route = func(q routeQuery) (int, error) {
		if q.iif != 0 && q.dst.String() == "203.0.113.9" {
			return fakeLAN, nil // a static route back into the local network
		}
		return inner(q)
	}
	got, _ := p.Probe("203.0.113.8", 0, nil, []string{"br-lan"})
	if got.Via != core.ProbeViaDirect || got.EgressIP != "198.51.100.1" {
		t.Errorf("by the uplink: %+v", got)
	}
	got, _ = p.Probe("203.0.113.9", 0, nil, []string{"br-lan"})
	if got.Via != core.ProbeViaDirect || got.EgressIP != "" {
		t.Errorf("another way than the router's own: %+v", got)
	}
}

// A prohibit route (another package's, or by hand) is a refusal too, not a
// failed question.
func TestProbeProhibitIsARefusal(t *testing.T) {
	k := &fakeKernel{tunnelUp: true}
	p := k.prober()
	p.route = func(routeQuery) (int, error) { return 0, syscall.EACCES }
	got, err := p.Probe("192.0.2.10", 0, probeRules, nil)
	if err != nil || got.Via != core.ProbeViaBlocked {
		t.Errorf("prohibit: %+v %v, want blocked", got, err)
	}
}

// The connection's rules are checked whatever the engine: they are put in
// place for a userspace engine too, and their loss would let marked traffic
// out by the uplink.
func TestUserspaceEngineVerifiesTheRules(t *testing.T) {
	m, _ := newTestVPN(t, &fakeEngine{})
	m.router = &fakeRouter{verifyErr: errors.New("rules gone")}
	if err := m.verifyRules(); err == nil {
		t.Error("a userspace engine's rules were not checked")
	}
}

// Addresses the router answers itself are refused at the field, not reported
// as the device failing to look the path up.
func TestProbeRefusesTheRoutersOwnAddresses(t *testing.T) {
	p := (&fakeKernel{tunnelUp: true}).prober()
	for _, a := range []string{"127.0.0.1", "0.0.0.0", "0.1.2.3", "255.255.255.255", "::1", "ff02::1", "fe80::1", "224.0.0.1"} {
		_, err := p.Probe(a, 0, probeRules, nil)
		var fe *core.FieldError
		if !errors.As(err, &fe) || fe.Field != "target" {
			t.Errorf("%s: %v, want a refusal at the target", a, err)
		}
	}
}

// The router's own LAN or uplink address under a rule "through" is refused at
// the field: the kernel answers it from its local table, and reporting that as
// "directly" would read as a leak.
func TestProbeRefusesAnAddressAssignedToTheRouter(t *testing.T) {
	own := netip.MustParseAddr("192.0.2.1")
	k := &fakeKernel{tunnelUp: true, own: own}
	_, err := k.prober().Probe(own.String(), 0, probeRules, nil)
	var fe *core.FieldError
	if !errors.As(err, &fe) || fe.Field != "target" {
		t.Fatalf("the router's own address: %v, want a refusal at the target", err)
	}
	if len(k.queries) != 0 {
		t.Errorf("the kernel was asked %d times about the router's own address, want none", len(k.queries))
	}
	// Another address of the same rule is still looked up.
	if got, err := k.prober().Probe("192.0.2.10", 0, probeRules, nil); err != nil || got.Via != core.ProbeViaConnection {
		t.Errorf("a neighbour of the router's address: %+v %v, want through the connection", got, err)
	}
}

// A blackhole route (another package's) answers EINVAL to a forwarded packet
// and again to the router's own: a refusal, not a failed question.
func TestBlackholeIsARefusal(t *testing.T) {
	k := &fakeKernel{tunnelUp: true, lan: &lanSide{index: fakeLAN, src4: netip.MustParseAddr("198.51.100.2")}}
	p := k.prober()
	p.route = func(routeQuery) (int, error) { return 0, syscall.EINVAL }
	v := p.view([]string{"br-lan"})
	if via, err := v.Lookup(netip.MustParseAddr("192.0.2.10"), true); err != nil || via != core.ProbeViaBlocked {
		t.Errorf("blackhole, marked: %s %v", via, err)
	}
	// Nothing applied yet, so no local network's side: asked as the
	// router's own from the start, a blackhole is still a refusal.
	if via, err := p.view(nil).Lookup(netip.MustParseAddr("192.0.2.10"), true); err != nil || via != core.ProbeViaBlocked {
		t.Errorf("blackhole, no LAN side: %s %v", via, err)
	}
	// EINVAL only for the forwarded question (a martian stand-in): the
	// router's own answer stands.
	p.route = func(q routeQuery) (int, error) {
		if q.iif != 0 {
			return 0, syscall.EINVAL
		}
		return fakeWAN, nil
	}
	if via, err := p.view([]string{"br-lan"}).Lookup(netip.MustParseAddr("192.0.2.10"), false); err != nil || via != core.ProbeViaDirect {
		t.Errorf("martian stand-in: %s %v, want the router's own answer", via, err)
	}
}
