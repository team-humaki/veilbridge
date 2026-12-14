// Package mock provides in-memory implementations of the core manager
// interfaces. They let the API layer (Phase 6) be tested without a real OS,
// adapter, or VPN engine. Not for production use.
package mock

import (
	"fmt"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/veilbridge-os/veilbridge/internal/core"
)

// VPN is an in-memory core.VPNManager. Import* appends fabricated nodes;
// Activate just records which node is current. Safe for concurrent use.
type VPN struct {
	mu     sync.Mutex
	nodes  []core.Node
	active string // ID of the active node
}

func (m *VPN) ImportConfig(raw []byte) ([]core.Node, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := core.Node{
		ID:       fmt.Sprintf("node-%d", len(m.nodes)+1),
		Name:     fmt.Sprintf("imported-%d", len(m.nodes)+1),
		Engine:   core.EngineAmneziaWG,
		Endpoint: "203.0.113.1:443",
	}
	m.nodes = append(m.nodes, n)
	return []core.Node{n}, nil
}

func (m *VPN) ImportSubscription(url string) ([]core.Node, error) {
	return m.ImportConfig(nil)
}

func (m *VPN) ListNodes() ([]core.Node, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]core.Node, len(m.nodes))
	copy(out, m.nodes)
	return out, nil
}

func (m *VPN) RemoveNode(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, n := range m.nodes {
		if n.ID == id {
			m.nodes = append(m.nodes[:i], m.nodes[i+1:]...)
			if m.active == id {
				m.active = ""
			}
			return nil
		}
	}
	return fmt.Errorf("mock: node %q not found", id)
}

func (m *VPN) Activate(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, n := range m.nodes {
		if n.ID == id {
			m.active = id
			return nil
		}
	}
	return fmt.Errorf("mock: node %q not found", id)
}

func (m *VPN) Status(id string) (core.NodeStatus, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, n := range m.nodes {
		if n.ID == id {
			// Only the node that is on has a tunnel, so only it has shaken
			// hands and moved bytes. A node that is off with a fresh handshake
			// contradicted itself on the README screenshot.
			if m.active != id {
				return core.NodeStatus{NodeID: id, HandshakeAgeSec: -1}, nil
			}
			return core.NodeStatus{
				NodeID:          id,
				Active:          true,
				HandshakeAgeSec: 5,
				RxBytes:         1024,
				TxBytes:         512,
			}, nil
		}
	}
	return core.NodeStatus{}, fmt.Errorf("mock: node %q not found", id)
}

// Routing is an in-memory core.RoutingManager. Apply is a no-op.
type Routing struct {
	mu    sync.Mutex
	rules []core.RouteRule
}

func (m *Routing) ListRules() ([]core.RouteRule, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]core.RouteRule, len(m.rules))
	copy(out, m.rules)
	return out, nil
}

func (m *Routing) SetRules(rules []core.RouteRule) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.rules = make([]core.RouteRule, len(rules))
	copy(m.rules, rules)
	return nil
}

func (m *Routing) Apply() error { return nil }

// demoConnection is the connection the demo's rules go through: up, with a
// recent handshake, so the screen shows rules in effect.
var demoConnection = core.RulesConnection{NodeID: "node-nl", Name: "amsterdam", State: core.ConnectionUp, HandshakeAgeSec: 5}

// demoPath answers like a device with a working connection whose table
// holds the default route: marked traffic goes through it, the rest directly.
func demoPath(_ netip.Addr, marked bool) (core.ProbeVia, error) {
	if marked {
		return core.ProbeViaConnection, nil
	}
	return core.ProbeViaDirect, nil
}

// Status reports every rule as the demo device would: in place, through a
// working connection.
func (m *Routing) Status() (core.RulesStatus, error) {
	rules, _ := m.ListRules()
	return core.EvaluateRules(rules, demoConnection, core.RoutingState{Marked: true, Applied: rules}, demoPath), nil
}

// Probe answers from the rules alone, with documentation addresses: what a
// working device would report.
func (m *Routing) Probe(target string, port int) (core.RouteProbe, error) {
	target = strings.TrimSpace(target)
	addr, err := netip.ParseAddr(target)
	if err != nil {
		if target == "" || strings.ContainsAny(target, " \t/") {
			return core.RouteProbe{}, core.Refuse("target", fmt.Errorf("%q is not an address or a name", target))
		}
		// A name: the demo resolves every one to the same address.
		addr = netip.MustParseAddr("192.0.2.10")
	}
	if port == 0 {
		port = 443
	}
	rules, _ := m.ListRules()
	out := core.RouteProbe{Target: target, Address: addr.String(), Port: port, Answered: true, LatencyMs: 42,
		Via: core.ProbeViaDirect, EgressIP: "198.51.100.1"}
	if r := core.MatchRule(addr, rules); r != nil {
		rule := *r
		out.Rule = &rule
		if r.Target == core.TargetTunnel {
			out.Via, out.Connection, out.EgressIP = core.ProbeViaConnection, demoConnection.Name, "203.0.113.20"
		}
	}
	return out, nil
}

// System is a core.SystemManager returning canned data. ProbePath reports the
// expected path as the actual one (always OK) — enough to exercise the API.
type System struct{}

func (System) Info() (core.SystemInfo, error) {
	return core.SystemInfo{
		Platform:     "mock",
		Hostname:     "veilbridge-mock",
		Model:        "VeilBridge Demo Router",
		Firmware:     "OpenWrt 24.10.8",
		Kernel:       "6.6.144",
		UptimeSec:    3600,
		CPUPercent:   1.5,
		LoadAvg:      [3]float64{0.03, 0.05, 0.01},
		MemUsed:      100 << 20,
		MemTotal:     512 << 20,
		StorageUsed:  12 << 20,
		StorageTotal: 45 << 20,
		WANIP:        "198.51.100.1",
		EgressIP:     "203.0.113.1",
		EgressGeo:    "NL / Amsterdam",
		TunnelUp:     true,
	}, nil
}

// Vitals is the cheap read a sampler uses. The demo has nothing expensive to
// avoid, but it implements the interface anyway: otherwise the demo would
// exercise the fallback path and the product would exercise the real one,
// and the two would drift.
func (System) Vitals() (core.Vitals, error) {
	return core.Vitals{
		CPUPercent:  1.5,
		MemUsed:     100 << 20,
		MemTotal:    512 << 20,
		StorageUsed: 12 << 20,
	}, nil
}

func (System) ProbePath(target string, expected core.Target) (core.PathProbe, error) {
	return core.PathProbe{
		Target:      target,
		ExpectedVia: expected,
		ActualVia:   expected,
		OK:          true,
		Detail:      "mock probe",
	}, nil
}

func (System) Diagnostics(target string) (string, error) {
	return fmt.Sprintf("mock diagnostics for %s\n", target), nil
}

// Network returns a canned two-interface router: a static LAN and a DHCP WAN
// with a default route. Addresses are from the documentation ranges (RFC 5737)
// so a demo screenshot can never leak a real network.
type Network struct{}

func (Network) Interfaces() ([]core.NetworkInterface, error) {
	return []core.NetworkInterface{
		{
			Name: "lan", Device: "br-lan", Up: true, Proto: "static",
			UptimeSec: 3600, IPv4: []string{"192.168.1.1/24"},
		},
		{
			Name: "wan", Device: "eth1", Up: true, Proto: "dhcp",
			UptimeSec: 3540, IPv4: []string{"198.51.100.42/24"},
			Gateway: "198.51.100.1", DNS: []string{"198.51.100.1"},
		},
	}, nil
}

func (m Network) WANInfo() (core.WANStatus, error) {
	ifaces, _ := m.Interfaces()
	return core.WANStatus{
		Interface:  ifaces[1],
		SelectedBy: "default-route",
		Candidates: []string{"wan"},
	}, nil
}

// FirewallInfo describes the stock firewall of a home router plus one port
// forward and one rule of the owner's, so the screen has both kinds to show.
// Addresses are from the documentation ranges and the private LAN range.
func (m Network) FirewallInfo() (core.FirewallStatus, error) {
	return core.FirewallStatus{
		Zones: []core.FirewallZone{
			{Name: "lan", Role: core.ZoneLocal, Networks: []string{"lan"}, Live: true,
				Input: core.ActionAccept, Output: core.ActionAccept, Forward: core.ActionAccept},
			{Name: "wan", Role: core.ZoneInternet, Networks: []string{"wan", "wan6"}, Live: true,
				Input: core.ActionReject, Output: core.ActionAccept, Forward: core.ActionReject, Masquerade: true},
		},
		Forwardings: []core.ZoneForwarding{{From: "lan", To: "wan"}},
		PortForwards: []core.PortForward{
			{ID: "@redirect[0]", Name: "NAS", Enabled: true, Protocols: []string{"tcp"},
				From: "wan", ExternalPort: "8443", ToAddress: "192.168.1.50", ToPort: "443"},
		},
		Rules: []core.FirewallRule{
			{ID: "@rule[0]", Name: "Allow-DHCP-Renew", Enabled: true, System: true, From: "wan",
				Protocols: []string{"udp"}, Ports: "68", Action: core.ActionAccept, Family: "ipv4",
				Unsupported: []string{}},
			{ID: "@rule[1]", Name: "Allow-Ping", Enabled: true, System: true, From: "wan",
				Protocols: []string{"icmp"}, Action: core.ActionAccept, Family: "ipv4",
				Unsupported: []string{core.RuleICMPTypes}},
			{ID: "@rule[9]", Name: "Block game console", Enabled: true, From: "lan", To: "wan",
				Protocols: []string{"tcp", "udp"}, Action: core.ActionReject, Unsupported: []string{}},
			// A rule made in LuCI with a condition the panel does not show: the
			// screen has to name it, and offer only on/off and removal.
			{ID: "@rule[10]", Name: "Kids bedtime", Enabled: false, From: "lan", To: "wan",
				Protocols: []string{"tcp", "udp"}, Action: core.ActionReject,
				Unsupported: []string{core.RuleSchedule, core.RuleSourceAddress}},
		},
	}, nil
}

// StaticRoutes shows the three states the routes screen has to draw: a route
// the kernel is using, a switched-off one, and one that is on but not in the
// kernel (its gateway is not on the connection's network — D-75 refuses that
// today, but a route written by hand or by LuCI can still be like this).
func (m Network) StaticRoutes() (core.RoutesStatus, error) {
	return core.RoutesStatus{
		Routes: []core.StaticRoute{
			{ID: "@route[0]", Name: "Office", Enabled: true, Family: "ipv4",
				Target: "10.20.0.0/16", Gateway: "192.168.1.2", Interface: "lan",
				Active: true, Unsupported: []string{}},
			{ID: "@route[1]", Name: "Lab", Enabled: false, Family: "ipv4",
				Target: "172.16.5.0/24", Gateway: "192.168.1.3", Interface: "lan",
				Metric: 10, Unsupported: []string{}},
			{ID: "@route[2]", Enabled: true, Family: "ipv4",
				Target: "203.0.113.0/24", Gateway: "10.99.99.1", Interface: "wan",
				Unsupported: []string{}},
			// Made in LuCI with its own table: named, not checked, on/off only.
			{ID: "@route[3]", Name: "Cameras", Enabled: true, Family: "ipv4",
				Target: "172.16.9.0/24", Gateway: "192.168.1.4", Interface: "lan",
				Unsupported: []string{core.RouteTable}},
			{ID: "@route6[0]", Enabled: true, Family: "ipv6",
				Target: "2001:db8:10::/48", Gateway: "fe80::2", Interface: "lan",
				Metric: 1024, Active: true, Unsupported: []string{}},
		},
		Interfaces: []core.RouteInterface{
			{Name: "lan", Up: true, IPv4: []string{"192.168.1.1/24"}},
			{Name: "wan", Up: true, IPv4: []string{"198.51.100.42/24"}},
		},
	}, nil
}

// LANInfo describes a plausible home network: a handout that is on, four
// clients and two addresses pinned by hand. It exists so the local-network
// screen can be seen and photographed without a router underneath — and so
// that the states worth looking at are present rather than convenient: one
// client announces no name, and one pinned device is not connected at all.
//
// Hardware addresses are locally administered (the `02:` prefix), which no
// vendor owns, so a demo screenshot cannot show anybody's real equipment.
//
// Writing is NOT implemented here, exactly as it is not for the uplink: the
// demo adapter reads, and the apply transaction belongs to a real device.
func (m Network) LANInfo() (core.LANStatus, error) {
	ifaces, _ := m.Interfaces()
	return core.LANStatus{
		Interface: ifaces[0],
		Handout: core.AddressHandout{
			Enabled: true, First: "192.168.1.100", Last: "192.168.1.249",
			LeaseSeconds: 43200,
		},
		Leases: []core.AddressLease{
			{MAC: "02:1a:a6:05:d4:9c", IP: "192.168.1.222", Hostname: "workshop-laptop", ExpiresSec: 42840},
			{MAC: "02:44:fd:18:0b:71", IP: "192.168.1.50", Hostname: "printer", ExpiresSec: 40100},
			{MAC: "02:0d:33:7a:55:c2", IP: "192.168.1.187", ExpiresSec: 30600},
			{MAC: "02:27:eb:4c:90:1e", IP: "192.168.1.60", Hostname: "storage", ExpiresSec: 12000},
		},
		Reserved: []core.ReservedAddress{
			{MAC: "02:44:fd:18:0b:71", IP: "192.168.1.50", Name: "printer", ID: "cfg01host"},
			{MAC: "02:27:eb:4c:90:1e", IP: "192.168.1.60", Name: "storage", ID: "cfg02host"},
		},
	}, nil
}

// Device lists a fixed set of devices; the plain mock has none, the demo one
// has a household (see NewDemoAdapter).
type Device struct {
	Devices []core.Device
}

func (d *Device) ListDevices() (core.DeviceList, error) {
	out := make([]core.Device, len(d.Devices))
	copy(out, d.Devices)
	return core.DeviceList{Devices: out, WatchingSec: 5400}, nil
}

func ago(s int64) *int64 { return &s }

// demoDevices is a household with the states worth looking at: a phone with a
// private address on 5 GHz, a laptop on 2.4 GHz with a weak signal, devices on
// the cable, one that gave no name, one that left 40 minutes ago. Addresses
// that are not private come from the range RFC 7042 sets aside for
// documentation (00:00:5e:00:53:xx), so no vendor's real equipment is shown.
func demoDevices() []core.Device {
	return []core.Device{
		{MAC: "02:1a:a6:05:d4:9c", ReportedName: "workshop-laptop", IPs: []string{"192.168.1.222"},
			Online: true, Link: core.DeviceLink{Kind: core.LinkWiFi, Band: "2.4", SignalDBm: -78}},
		{MAC: "02:44:fd:18:0b:71", ReportedName: "printer", IPs: []string{"192.168.1.50"},
			ReservedIP: "192.168.1.50", Online: true, Link: core.DeviceLink{Kind: core.LinkCable}},
		{MAC: "02:0d:33:7a:55:c2", IPs: []string{"192.168.1.187"},
			Online: true, Link: core.DeviceLink{Kind: core.LinkWiFi, Band: "5", SignalDBm: -52}},
		{MAC: "02:27:eb:4c:90:1e", ReportedName: "storage", ReservedIP: "192.168.1.60",
			LastSeenSec: ago(2400), Link: core.DeviceLink{Kind: core.LinkCable}},
		{MAC: "00:00:5e:00:53:10", ReportedName: "living-room-tv", IPs: []string{"192.168.1.141", "fd00:db8:1::141"},
			Online: true, Link: core.DeviceLink{Kind: core.LinkCable}},
		{MAC: "00:00:5e:00:53:21", ReportedName: "tablet", IPs: []string{"192.168.1.163"},
			Online: true, Link: core.DeviceLink{Kind: core.LinkWiFi, Band: "5", SignalDBm: -61}},
	}
}

// Adapter bundles the mock managers into a core.Adapter.
type Adapter struct {
	vpn     *VPN
	routing *Routing
	system  System
	network Network
	device  *Device
	applier *Applier
}

// NewAdapter returns a fully wired mock adapter.
func NewAdapter() *Adapter {
	return &Adapter{vpn: &VPN{}, routing: &Routing{}, device: &Device{}, applier: &Applier{}}
}

// Applier is an in-memory core.ConfigApplier: it counts what it was asked to
// do, so the API layer and demo mode can exercise the apply transaction with
// no OS underneath. Failures are injectable, because the paths worth testing
// are the ones where snapshot, commit or revert goes wrong.
type Applier struct {
	mu sync.Mutex

	Snapshots int
	Commits   int
	Reverts   int

	SnapshotErr error
	CommitErr   error
	RevertErr   error
}

func (a *Applier) Snapshot() (core.Snapshot, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.Snapshots++
	if a.SnapshotErr != nil {
		return core.Snapshot{}, a.SnapshotErr
	}
	return core.Snapshot{
		ID:      fmt.Sprintf("mock-snap-%d", a.Snapshots),
		Taken:   time.Now(),
		Payload: []byte("mock-config"),
	}, nil
}

func (a *Applier) Commit() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.Commits++
	return a.CommitErr
}

func (a *Applier) Revert(core.Snapshot) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.Reverts++
	return a.RevertErr
}

// Seed pre-populates the manager with nodes and marks activeID as the current
// egress. It exists so a demo instance can show a populated UI without an OS,
// a router, or a real VPN endpoint.
func (m *VPN) Seed(activeID string, nodes ...core.Node) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.nodes = append(m.nodes, nodes...)
	m.active = activeID
}

// NewDemoAdapter returns a mock adapter pre-loaded with plausible sample data.
// Every address it reports comes from the IANA documentation ranges (RFC 5737),
// so demo output is safe to publish as screenshots.
func NewDemoAdapter() *Adapter {
	a := NewAdapter()
	a.vpn.Seed("node-nl",
		core.Node{ID: "node-nl", Name: "amsterdam", Engine: core.EngineAmneziaWG, Endpoint: "203.0.113.10:443"},
		core.Node{ID: "node-fi", Name: "helsinki", Engine: core.EngineAmneziaWG, Endpoint: "203.0.113.20:51820"},
	)
	_ = a.routing.SetRules([]core.RouteRule{
		{ID: "r1", Kind: core.RuleDomain, Value: "example.com", Target: core.TargetTunnel},
		{ID: "r2", Kind: core.RuleSubnet, Value: "198.51.100.0/24", Target: core.TargetDirect},
	})
	a.device.Devices = demoDevices()
	return a
}

func (*Adapter) Platform() string { return "mock" }

// Capabilities describes a plausible device: a router with radios and a
// switch but no USB port. The demo screenshots are taken from this, so it has
// to look like hardware somebody owns - including one capability that is off,
// because a UI that never renders a disabled section is a UI nobody tested.
func (*Adapter) Capabilities() core.Capabilities {
	return core.Capabilities{
		core.CapWiFi:        {Available: true},
		core.CapSwitchPorts: {Available: true},
		core.CapKernelTUN:   {Available: true},
		core.CapIPv6:        {Available: true},
		core.CapDHCPServer:  {Available: true},
		core.CapUSB: {
			Reason: "this device has no USB port",
			Detail: "no USB controller on this board",
		},
	}
}
func (a *Adapter) VPN() core.VPNManager         { return a.vpn }
func (a *Adapter) Routing() core.RoutingManager { return a.routing }
func (a *Adapter) System() core.SystemManager   { return a.system }
func (a *Adapter) Network() core.NetworkManager { return a.network }
func (a *Adapter) Device() core.DeviceManager   { return a.device }
func (a *Adapter) Applier() core.ConfigApplier  { return a.applier }

// WiFi offers the demo Wi-Fi (#57): read-only, like the rest of the demo
// network — edits answer "not in this version".
func (*Adapter) WiFi() core.WiFiManager { return WiFi{} }

// WiFi is a demo router with two radios and one network on both. The numbers
// agree with the demo devices on Wi-Fi.
type WiFi struct{}

func (WiFi) Status() (core.WiFiStatus, error) {
	ch := func(radar bool, nums ...int) []core.WiFiChannel {
		out := make([]core.WiFiChannel, 0, len(nums))
		for _, n := range nums {
			out = append(out, core.WiFiChannel{Channel: n, Radar: radar && n >= 52})
		}
		return out
	}
	return core.WiFiStatus{
		Country: "DE",
		Radios: []core.WiFiRadio{
			{ID: "radio0", Band: "2.4", Enabled: true, Auto: true, ChannelNow: 6, Width: 20, Widths: []int{20, 40},
				Channels: ch(false, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13), Devices: 1, State: core.RadioUp},
			{ID: "radio1", Band: "5", Enabled: true, Auto: true, ChannelNow: 44, Width: 80, Widths: []int{20, 40, 80, 160},
				Channels: ch(true, 36, 40, 44, 48, 52, 56, 60, 64, 100, 104, 108, 112), Devices: 2, State: core.RadioUp},
		},
		Networks: []core.WiFiNetwork{
			{ID: "default_radio0", Kind: core.WiFiKindMain, SSID: "Home-Net", Enabled: true,
				Security: core.WiFiWPA2WPA3, Radios: []string{"radio0", "radio1"}, Devices: 3, HasPassword: true},
			// The guest network (#58), with nobody on it: the demo devices
			// are all at home.
			{ID: "guest_radio0", Kind: core.WiFiKindGuest, SSID: "Guests", Enabled: true,
				Security: core.WiFiWPA2WPA3, Radios: []string{"radio0", "radio1"}, HasPassword: true},
		},
		Guest: &core.WiFiGuest{State: core.GuestOn, Network: "guest_radio0", IPv6: true, OnAir: true},
		Here:  nil,
	}, nil
}
func (WiFi) WiFiPassword(id string) (string, error) {
	if id == "guest_radio0" {
		return "guest-tea-815", nil
	}
	return "river-lamp-2026", nil
}
func (WiFi) StageRadio(string, core.RadioConfig) ([]core.ConfigChange, error) {
	return nil, core.ErrNotImplemented
}
func (WiFi) StageCountry(string) ([]core.ConfigChange, error) { return nil, core.ErrNotImplemented }
func (WiFi) StageAccess(string, core.AccessConfig) ([]core.ConfigChange, error) {
	return nil, core.ErrNotImplemented
}
func (WiFi) StageGuest(core.GuestConfig) ([]core.ConfigChange, error) {
	return nil, core.ErrNotImplemented
}
func (WiFi) StageGuestEnabled(bool) ([]core.ConfigChange, error) { return nil, core.ErrNotImplemented }
func (WiFi) StageGuestRemove() ([]core.ConfigChange, error)      { return nil, core.ErrNotImplemented }

// Compile-time guarantees that the mocks satisfy the core interfaces.
var (
	_ core.VPNManager       = (*VPN)(nil)
	_ core.RoutingManager   = (*Routing)(nil)
	_ core.SystemManager    = System{}
	_ core.NetworkManager   = Network{}
	_ core.LANReader        = Network{}
	_ core.FirewallReader   = Network{}
	_ core.RouteReader      = Network{}
	_ core.DeviceManager    = (*Device)(nil)
	_ core.Adapter          = (*Adapter)(nil)
	_ core.CapabilityProbe  = (*Adapter)(nil)
	_ core.WiFiProvider     = (*Adapter)(nil)
	_ core.WiFiGuestManager = WiFi{}
)
