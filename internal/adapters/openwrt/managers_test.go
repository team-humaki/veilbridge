package openwrt

import (
	"context"
	"net"
	"net/http"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/veilbridge-os/veilbridge/internal/config"
	"github.com/veilbridge-os/veilbridge/internal/core"
	"github.com/veilbridge-os/veilbridge/internal/vpn"
)

// fakeEngine is a vpn.Engine that records up/down without real networking, so
// adapter logic (import/list/remove/activate bookkeeping) can be tested offline.
type fakeEngine struct {
	up        bool
	upErr     error
	handshake int
	dialer    vpn.Dialer
}

func (f *fakeEngine) Up(cfg vpn.NodeConfig) error {
	if f.upErr != nil {
		return f.upErr
	}
	f.up = true
	return nil
}
func (f *fakeEngine) Down() error { f.up = false; return nil }
func (f *fakeEngine) Stats() (vpn.Stats, error) {
	return vpn.Stats{HandshakeAgeSec: f.handshake, RxBytes: 10, TxBytes: 20}, nil
}
func (f *fakeEngine) Dialer() (vpn.Dialer, error) { return f.dialer, nil }

// fakeKernelEngine mimics a kernel engine: no Dialer, but a TUN interface name
// while up (satisfies vpn.InterfaceEngine). Lets us test the OpenWrt probe path
// — egress verified by interface, not Dialer — without root or a real tunnel.
type fakeKernelEngine struct{ up bool }

func (f *fakeKernelEngine) Up(vpn.NodeConfig) error { f.up = true; return nil }
func (f *fakeKernelEngine) Down() error             { f.up = false; return nil }
func (f *fakeKernelEngine) Stats() (vpn.Stats, error) {
	return vpn.Stats{HandshakeAgeSec: 1, RxBytes: 10, TxBytes: 20}, nil
}
func (f *fakeKernelEngine) Dialer() (vpn.Dialer, error) { return nil, nil }
func (f *fakeKernelEngine) TunName() string {
	if !f.up {
		return ""
	}
	return "awg0"
}

// stubDialer is a non-nil vpn.Dialer; it never actually dials (the egress func
// is stubbed in tests, so DialContext is never called).
type stubDialer struct{}

func (stubDialer) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	return nil, context.Canceled
}

const sampleConf = `[Interface]
PrivateKey = aGVsbG9wcml2YXRla2V5ZXhhbXBsZWJhc2U2NHN0cmluZw==
Address = 10.8.1.4/32
DNS = 1.1.1.1
Jc = 4

[Peer]
PublicKey = c2VydmVycHVibGlja2V5ZXhhbXBsZWJhc2U2NHN0cmluZ2hlcmU=
Endpoint = 203.0.113.20:51820
AllowedIPs = 0.0.0.0/0
`

func newTestVPN(t *testing.T, eng vpn.Engine) (*vpnManager, *config.Store) {
	t.Helper()
	store := config.NewStore(filepath.Join(t.TempDir(), "config.json"))
	return newVPNManager(store, eng), store
}

func TestVPNImportListRemove(t *testing.T) {
	m, _ := newTestVPN(t, &fakeEngine{})

	nodes, err := m.ImportConfig([]byte(sampleConf))
	if err != nil || len(nodes) != 1 {
		t.Fatalf("import: nodes=%d err=%v", len(nodes), err)
	}
	id := nodes[0].ID

	// Re-import of the same conf must NOT duplicate (stable ID from peer key).
	if _, err := m.ImportConfig([]byte(sampleConf)); err != nil {
		t.Fatalf("re-import: %v", err)
	}
	all, _ := m.ListNodes()
	if len(all) != 1 {
		t.Errorf("re-import duplicated node: %d nodes", len(all))
	}

	if err := m.RemoveNode(id); err != nil {
		t.Fatalf("remove: %v", err)
	}
	all, _ = m.ListNodes()
	if len(all) != 0 {
		t.Errorf("expected 0 nodes after remove, got %d", len(all))
	}
}

func TestVPNActivateBookkeeping(t *testing.T) {
	eng := &fakeEngine{handshake: 3}
	m, store := newTestVPN(t, eng)
	nodes, _ := m.ImportConfig([]byte(sampleConf))
	id := nodes[0].ID

	if err := m.Activate(id); err != nil {
		t.Fatalf("activate: %v", err)
	}
	if !eng.up {
		t.Error("engine should be up after Activate")
	}
	// Active node is persisted in settings.
	doc, _ := store.Load()
	if doc.Settings.ActiveNodeID != id {
		t.Errorf("active node not persisted: %q", doc.Settings.ActiveNodeID)
	}
	// Status reflects active + handshake from the engine.
	st, _ := m.Status(id)
	if !st.Active || st.HandshakeAgeSec != 3 {
		t.Errorf("status wrong: %+v", st)
	}

	// Removing the active node tears it down and clears the active setting.
	if err := m.RemoveNode(id); err != nil {
		t.Fatalf("remove active: %v", err)
	}
	if eng.up {
		t.Error("engine should be down after removing active node")
	}
	doc, _ = store.Load()
	if doc.Settings.ActiveNodeID != "" {
		t.Errorf("active node should be cleared, got %q", doc.Settings.ActiveNodeID)
	}
}

func TestRoutingManagerPersistAndValidate(t *testing.T) {
	store := config.NewStore(filepath.Join(t.TempDir(), "config.json"))
	r := newRoutingManager(store)

	good := []core.RouteRule{{ID: "1", Kind: core.RuleSubnet, Value: "10.0.0.0/8", Target: core.TargetTunnel}}
	if err := r.SetRules(good); err != nil {
		t.Fatalf("set good rules: %v", err)
	}
	got, _ := r.ListRules()
	if len(got) != 1 || got[0].Value != "10.0.0.0/8" {
		t.Errorf("rules not persisted: %+v", got)
	}

	// Bad CIDR is rejected at SetRules (validated by rendering), not persisted.
	bad := []core.RouteRule{{ID: "2", Kind: core.RuleSubnet, Value: "not-a-cidr", Target: core.TargetTunnel}}
	if err := r.SetRules(bad); err == nil {
		t.Error("expected SetRules to reject a bad CIDR")
	}
	got, _ = r.ListRules()
	if len(got) != 1 {
		t.Errorf("bad rules should not have replaced good ones: %+v", got)
	}
}

func TestProbePathNoTunnel(t *testing.T) {
	m, _ := newTestVPN(t, &fakeEngine{})
	sys := newSystemManager(m, nil)
	sys.egress = func(func(*http.Request) (*http.Response, error)) string { return "198.51.100.1" }
	// No active tunnel → everything is direct; expecting direct → OK.
	probe, err := sys.ProbePath("example.com", core.TargetDirect)
	if err != nil {
		t.Fatalf("probe: %v", err)
	}
	if probe.ActualVia != core.TargetDirect || !probe.OK {
		t.Errorf("no-tunnel probe wrong: %+v", probe)
	}
}

func TestProbePathThroughTunnel(t *testing.T) {
	eng := &fakeEngine{dialer: stubDialer{}}
	m, _ := newTestVPN(t, eng)
	nodes, _ := m.ImportConfig([]byte(sampleConf))
	if err := m.Activate(nodes[0].ID); err != nil {
		t.Fatalf("activate: %v", err)
	}
	sys := newSystemManager(m, nil)
	// Direct egress vs tunnel egress differ → traffic took the tunnel.
	calls := 0
	sys.egress = func(func(*http.Request) (*http.Response, error)) string {
		calls++
		if calls == 1 {
			return "198.51.100.1" // direct
		}
		return "203.0.113.20" // tunnel
	}
	probe, err := sys.ProbePath("youtube.com", core.TargetTunnel)
	if err != nil {
		t.Fatalf("probe: %v", err)
	}
	if probe.ActualVia != core.TargetTunnel || !probe.OK {
		t.Errorf("tunnel probe wrong: %+v", probe)
	}
}

// TestProbePathKernelTunnel: the OpenWrt path — a kernel engine has no Dialer,
// so the probe must verify egress via the TUN interface and still report tunnel.
func TestProbePathKernelTunnel(t *testing.T) {
	eng := &fakeKernelEngine{}
	m, _ := newTestVPN(t, eng)
	nodes, _ := m.ImportConfig([]byte(sampleConf))
	if err := m.Activate(nodes[0].ID); err != nil {
		t.Fatalf("activate: %v", err)
	}
	sys := newSystemManager(m, nil)
	calls := 0
	sys.egress = func(func(*http.Request) (*http.Response, error)) string {
		calls++
		if calls == 1 {
			return "198.51.100.1" // direct WAN
		}
		return "203.0.113.20" // via awg0
	}
	probe, err := sys.ProbePath("youtube.com", core.TargetTunnel)
	if err != nil {
		t.Fatalf("probe: %v", err)
	}
	if probe.ActualVia != core.TargetTunnel || !probe.OK {
		t.Errorf("kernel tunnel probe wrong: %+v", probe)
	}
}

func TestValidHost(t *testing.T) {
	ok := []string{"1.1.1.1", "example.com", "sub-domain.example.io", "2001:db8::1"}
	bad := []string{"", "a b", "x;rm -rf", "$(whoami)", "a/b", "-n", "-s1000", " example.com", "example.com:443", "::ffff:zz"}
	for _, s := range ok {
		if !validHost(s) {
			t.Errorf("validHost(%q) = false, want true", s)
		}
	}
	for _, s := range bad {
		if validHost(s) {
			t.Errorf("validHost(%q) = true, want false", s)
		}
	}
}

func TestDiagnosticsRunsPingAndTraceroute(t *testing.T) {
	sys := &systemManager{}
	var calls [][]string
	sys.run = func(_ context.Context, name string, args ...string) ([]byte, error) {
		calls = append(calls, append([]string{name}, args...))
		return []byte(name + " ok\n"), nil
	}
	out, err := sys.Diagnostics("example.com")
	if err != nil {
		t.Fatalf("Diagnostics: %v", err)
	}
	if len(calls) != 2 {
		t.Fatalf("calls = %d, want ping then traceroute: %v", len(calls), calls)
	}
	wantPing := []string{pingProgram, "-c", "4", "-W", "1", "example.com"}
	if strings.Join(calls[0], " ") != strings.Join(wantPing, " ") {
		t.Errorf("ping call = %v, want %v", calls[0], wantPing)
	}
	tr := calls[1]
	wantTrace := []string{tracerouteProgram, "-n", "-m", "8", "-w", "1", "-q", "1", "example.com"}
	if strings.Join(tr, " ") != strings.Join(wantTrace, " ") {
		t.Errorf("traceroute call = %v, want %v", tr, wantTrace)
	}
	if !strings.Contains(out, "=== ping ===") || !strings.Contains(out, "=== traceroute ===") {
		t.Errorf("output missing sections:\n%s", out)
	}
	if !strings.Contains(out, pingProgram+" ok") || !strings.Contains(out, tracerouteProgram+" ok") {
		t.Errorf("output missing command bodies:\n%s", out)
	}
}

func TestDiagnosticsIPv6UsesTraceroute6(t *testing.T) {
	sys := &systemManager{}
	var bins []string
	sys.run = func(_ context.Context, name string, args ...string) ([]byte, error) {
		bins = append(bins, name)
		return []byte("ok\n"), nil
	}
	if _, err := sys.Diagnostics("2001:db8::1"); err != nil {
		t.Fatalf("Diagnostics: %v", err)
	}
	if len(bins) != 2 || bins[0] != pingProgram || bins[1] != traceroute6Program {
		t.Errorf("bins = %v, want ping then traceroute6", bins)
	}
}

func TestDiagnosticsRejectsInvalidHostWithoutExec(t *testing.T) {
	sys := &systemManager{}
	sys.run = func(context.Context, string, ...string) ([]byte, error) {
		t.Fatal("run must not be called for an invalid target")
		return nil, nil
	}
	if _, err := sys.Diagnostics("x;rm -rf"); err == nil {
		t.Fatal("expected invalid target error")
	}
}

func TestDiagnosticsKeepsPingWhenTracerouteCannotRun(t *testing.T) {
	sys := &systemManager{}
	sys.run = func(_ context.Context, name string, args ...string) ([]byte, error) {
		if name == pingProgram {
			return []byte("PING ok\n"), nil
		}
		return nil, exec.ErrNotFound
	}
	out, err := sys.Diagnostics("example.com")
	if err != nil {
		t.Fatalf("Diagnostics: %v (ping ran, so the output must come back)", err)
	}
	if !strings.Contains(out, "PING ok") || !strings.Contains(out, "(could not run: ") {
		t.Errorf("want ping output and a note that traceroute could not run:\n%s", out)
	}
}

// An unreachable host makes ping exit 1. That is the case a traceroute is for,
// so its output must come back, not an error that drops it.
func TestDiagnosticsUnreachableHostReturnsTraceroute(t *testing.T) {
	exitErr := exec.Command("sh", "-c", "exit 1").Run()
	if exitErr == nil {
		t.Fatal("could not produce an exit error")
	}
	sys := &systemManager{}
	sys.run = func(_ context.Context, name string, args ...string) ([]byte, error) {
		if name == pingProgram {
			return []byte("4 packets transmitted, 0 packets received, 100% packet loss\n"), exitErr
		}
		return []byte(" 1  192.0.2.1  0.5 ms\n 2  *\n"), nil
	}
	out, err := sys.Diagnostics("example.com")
	if err != nil {
		t.Fatalf("Diagnostics: %v", err)
	}
	if !strings.Contains(out, "100% packet loss") || !strings.Contains(out, "192.0.2.1") {
		t.Errorf("want both outputs:\n%s", out)
	}
	if strings.Contains(out, "could not run") || strings.Contains(out, "time limit") {
		t.Errorf("a non-zero exit is a result, not a failure:\n%s", out)
	}
}

// killable runs a shell line the way runCommand runs a program, so the time
// limit kills it for real: a killed process exits "signal: killed".
func killable(ctx context.Context, line string) ([]byte, error) {
	return exec.CommandContext(ctx, "sh", "-c", line).CombinedOutput()
}

// Every program Diagnostics runs is one the adapter's allow-list names, so
// in production runCommand does not refuse it.
func TestDiagnosticsRunsOnlyAllowedPrograms(t *testing.T) {
	for _, target := range []string{"example.com", "192.0.2.1", "2001:db8::1"} {
		sys := &systemManager{}
		sys.run = func(_ context.Context, name string, args ...string) ([]byte, error) {
			if !allowedCommands[name] {
				t.Errorf("%s: runs %q, which is not in allowedCommands", target, name)
			}
			return nil, nil
		}
		if _, err := sys.Diagnostics(target); err != nil {
			t.Fatal(err)
		}
	}
}

func TestDiagnosticsIPv4UsesTraceroute(t *testing.T) {
	sys := &systemManager{}
	var bins []string
	sys.run = func(_ context.Context, name string, args ...string) ([]byte, error) {
		bins = append(bins, name)
		return nil, nil
	}
	if _, err := sys.Diagnostics("192.0.2.1"); err != nil {
		t.Fatal(err)
	}
	if len(bins) != 2 || bins[1] != tracerouteProgram {
		t.Errorf("bins = %v, want traceroute for an IPv4 address", bins)
	}
}

// The time limit kills a running command, which then exits "signal: killed"
// like any other non-zero exit. The section has to say it was cut short.
func TestDiagnosticsMarksTimeLimit(t *testing.T) {
	sys := &systemManager{diagBudget: 100 * time.Millisecond}
	sys.run = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		if name == pingProgram {
			return []byte("PING ok\n"), nil
		}
		// No newline at the end: killed in the middle of a line.
		return killable(ctx, "printf ' 1  192.0.2.1  0.5 ms'; exec sleep 5")
	}
	out, err := sys.Diagnostics("example.com")
	if err != nil {
		t.Fatalf("Diagnostics: %v", err)
	}
	if !strings.Contains(out, " 1  192.0.2.1  0.5 ms\n(stopped: time limit reached)\n") {
		t.Errorf("want the partial traceroute and a time-limit note:\n%s", out)
	}
}

// Both commands share one budget - one deadline, not one each - below what a
// client waits for an answer.
func TestDiagnosticsRunsWithinItsBudget(t *testing.T) {
	sys := &systemManager{}
	var deadlines []time.Time
	sys.run = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		dl, ok := ctx.Deadline()
		if !ok {
			t.Fatalf("%s runs without a deadline", name)
		}
		deadlines = append(deadlines, dl)
		time.Sleep(10 * time.Millisecond)
		return nil, nil
	}
	if _, err := sys.Diagnostics("example.com"); err != nil {
		t.Fatal(err)
	}
	if len(deadlines) != 2 {
		t.Fatalf("calls = %d, want 2", len(deadlines))
	}
	if !deadlines[0].Equal(deadlines[1]) {
		t.Errorf("deadlines %v and %v differ: each command got its own budget", deadlines[0], deadlines[1])
	}
	if left := time.Until(deadlines[0]); left > 15*time.Second || left < 14*time.Second {
		t.Errorf("time left = %s, want the 15 s budget", left)
	}
}

// ping and traceroute share one budget: when ping spends it all, traceroute
// gets none, the answer still carries ping's output, and says why the
// traceroute is missing.
func TestDiagnosticsShareOneBudget(t *testing.T) {
	sys := &systemManager{diagBudget: 100 * time.Millisecond}
	var traced bool
	sys.run = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		if name == pingProgram {
			return killable(ctx, "echo 'PING example.com'; exec sleep 5")
		}
		traced = true
		return nil, nil
	}
	out, err := sys.Diagnostics("example.com")
	if err != nil {
		t.Fatalf("Diagnostics: %v (ping ran, so the output must come back)", err)
	}
	if traced {
		t.Error("traceroute ran after ping had spent the whole budget")
	}
	want := "=== ping ===\nPING example.com\n(stopped: time limit reached)\n" +
		"=== traceroute ===\n(not run: time limit reached)\n"
	if out != want {
		t.Errorf("output = %q, want %q", out, want)
	}
}

func TestDiagnosticsTrimsTheTarget(t *testing.T) {
	sys := &systemManager{}
	var got []string
	sys.run = func(_ context.Context, name string, args ...string) ([]byte, error) {
		got = append(got, args[len(args)-1])
		return nil, nil
	}
	if _, err := sys.Diagnostics(" example.com "); err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, ",") != "example.com,example.com" {
		t.Errorf("targets passed = %q, want the trimmed name", got)
	}
}

func TestDiagnosticsFailsWhenNothingRan(t *testing.T) {
	sys := &systemManager{}
	sys.run = func(context.Context, string, ...string) ([]byte, error) {
		return nil, exec.ErrNotFound
	}
	if _, err := sys.Diagnostics("example.com"); err == nil {
		t.Fatal("want an error when neither ping nor traceroute could run")
	}
}
