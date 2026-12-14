package openwrt

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/veilbridge-os/veilbridge/internal/adapters/openwrt/ubus"
	"github.com/veilbridge-os/veilbridge/internal/core"
	"github.com/veilbridge-os/veilbridge/internal/vpn"
)

// systemManager answers the dashboard and runs egress-comparing path probes.
// It borrows the VPN manager to know the active node and its dialer.
//
// Two sources, deliberately: ubus is asked first because it is the device's
// own account of itself (model, firmware, overlay space — none of which /proc
// knows), and /proc is kept as the answer of last resort. A dashboard that
// goes blank because one fork failed is worse than one showing slightly less.
type systemManager struct {
	vpn *vpnManager
	// platform labels SystemInfo (e.g. "openwrt"); set by the adapter ctor.
	platform string
	// egress resolves the public IP reached via the given HTTP-do function.
	// Overridable in tests so probes don't hit the real network.
	egress func(do func(*http.Request) (*http.Response, error)) string
	// bus is the ubus client, nil on a host that has no ubus (tests, dev
	// machines). Nil is a supported state, not a bug: see enrich.
	bus *ubus.Client
	// procCPU and procUptime are the /proc fallback readings, injectable
	// because otherwise the tests for "a zero from ubus must not overwrite
	// them" would pass for the wrong reason on any machine without /proc
	// (every macOS dev box): there the fallback is zero too, and agreeing
	// with a broken implementation is not a passing test.
	procCPU    func() float64
	procUptime func() int64
	procMem    func() (used, total int64)
	// run is the seam Diagnostics runs ping and traceroute through. Tests
	// replace it; production uses runCommand and its allow-list.
	run commandRunner
	// diagBudget bounds a whole Diagnostics call; zero means diagnosticsBudget.
	diagBudget time.Duration
	// wanIP caches "what is our public address", because the only way to
	// learn it is to ask somebody outside this device. See cachedEgress.
	wanMu   sync.Mutex
	wanIP   string
	wanAt   time.Time
	wanTTL  time.Duration
	nowFunc func() time.Time
	// board is cached after the first successful read. A router does not
	// change its model or firmware while running, and the dashboard polls.
	boardOnce sync.Once
	board     ubus.Board
	boardOK   bool
}

func newSystemManager(v *vpnManager, bus *ubus.Client) *systemManager {
	return &systemManager{
		vpn: v, platform: "openwrt", egress: egressIP, bus: bus,
		procCPU: readLoadAsCPU, procUptime: readUptime, procMem: readMem,
		wanTTL: time.Minute, nowFunc: time.Now,
	}
}

func (m *systemManager) Info() (core.SystemInfo, error) {
	info := core.SystemInfo{Platform: m.platform}
	info.Hostname, _ = os.Hostname()
	info.UptimeSec = m.procUptime()
	info.MemUsed, info.MemTotal = m.procMem()
	info.CPUPercent = m.procCPU()
	// Which engine is actually driving tunnels (M1.7). Derived from the engine
	// in hand rather than stored: a field could disagree with reality after a
	// fallback, a type assertion cannot.
	info.TunnelEngine = tunnelEngineKind(m.vpn.engine)
	m.enrich(&info)

	// Direct WAN IP (no tunnel) — best effort, short timeout, and cached. See
	// cachedEgress: this is the one part of the snapshot that leaves the
	// device, and the snapshot is read on a timer.
	info.WANIP = m.cachedEgress()

	// If a tunnel is active, report its egress + that traffic flows through it.
	// Userspace engines expose a Dialer; kernel engines (OpenWrt) a TUN interface.
	switch d := m.vpn.activeDialer(); {
	case d != nil:
		info.EgressIP = m.egressVia(d)
	default:
		if tun := m.vpn.activeTunName(); tun != "" {
			info.EgressIP = m.egressViaInterface(tun)
		}
	}
	if info.EgressIP != "" {
		info.TunnelUp = info.EgressIP != info.WANIP
	} else {
		info.EgressIP = info.WANIP
	}
	return info, nil
}

// ProbePath checks whether traffic to target egresses via the expected path.
// It does NOT trust HTTP status — it compares the egress IP reached through the
// tunnel against the direct WAN IP (D-5, the "curl 200 ≠ tunnel" lesson).
func (m *systemManager) ProbePath(target string, expected core.Target) (core.PathProbe, error) {
	probe := core.PathProbe{Target: target, ExpectedVia: expected}

	direct := m.egress(http.DefaultClient.Do)

	// Resolve the tunnel egress regardless of engine type: userspace engines via
	// their Dialer, kernel engines (OpenWrt) by binding to the tunnel interface.
	dialer := m.vpn.activeDialer()
	tun := m.vpn.activeTunName()
	var through string
	switch {
	case dialer != nil:
		through = m.egressVia(dialer)
	case tun != "":
		through = m.egressViaInterface(tun)
	}

	switch {
	case dialer == nil && tun == "":
		// No tunnel up: everything goes direct.
		probe.ActualVia = core.TargetDirect
		probe.Detail = fmt.Sprintf("no active tunnel; egress=%s", direct)
	case through == "":
		probe.ActualVia = core.TargetDirect
		probe.Detail = "tunnel up but no traffic flowed through it"
	case through != direct:
		probe.ActualVia = core.TargetTunnel
		probe.Detail = fmt.Sprintf("tunnel egress=%s (direct=%s)", through, direct)
	default:
		probe.ActualVia = core.TargetDirect
		probe.Detail = fmt.Sprintf("tunnel egress == direct (%s)", direct)
	}
	probe.OK = probe.ActualVia == expected
	return probe, nil
}

// The diagnostics programs, by full path like every program this package
// runs: busybox applets on both supported OpenWrt branches.
const (
	pingProgram        = "/bin/ping"
	tracerouteProgram  = "/bin/traceroute"
	traceroute6Program = "/bin/traceroute6"
)

// diagnosticsBudget bounds ping and traceroute together, below the time a
// client waits for an HTTP answer.
const diagnosticsBudget = 15 * time.Second

func (m *systemManager) Diagnostics(target string) (string, error) {
	target = strings.TrimSpace(target)
	if !validHost(target) {
		return "", fmt.Errorf("openwrt: invalid diagnostics target %q", target)
	}
	budget := m.diagBudget
	if budget == 0 {
		budget = diagnosticsBudget
	}
	ctx, cancel := context.WithTimeout(context.Background(), budget)
	defer cancel()
	runner := m.run
	if runner == nil {
		runner = runCommand
	}
	// A command the time limit killed exits with "signal: killed", like any
	// other non-zero exit; ctx is what tells the two apart.
	run := func(name string, args ...string) ([]byte, error) {
		if ctx.Err() != nil {
			return nil, errDiagNoTime
		}
		out, err := runner(ctx, name, args...)
		if err != nil && ctx.Err() != nil {
			err = ctx.Err()
		}
		return out, err
	}
	// An unreachable host is when a traceroute matters most, so a command that
	// ran and exited non-zero is a result, not a failure: its output goes back.
	// Only a target nothing could run against is an error.
	// ping: -c 4 four pings, -W 1 wait 1s after the last (busybox waits 10s by
	// default, which ate most of the budget for an unreachable host).
	pingOut, pingErr := run(pingProgram, "-c", "4", "-W", "1", target)
	// Bound traceroute so a 30-hop default cannot outlive the HTTP request.
	// -n numeric, -m 8 hops, -w 1s per probe, -q 1 probe per hop.
	traceBin := tracerouteProgram
	if ip := net.ParseIP(target); ip != nil && ip.To4() == nil {
		traceBin = traceroute6Program
	}
	traceOut, traceErr := run(traceBin, "-n", "-m", "8", "-w", "1", "-q", "1", target)

	var b strings.Builder
	writeDiagSection(&b, path.Base(pingProgram), pingOut, pingErr)
	writeDiagSection(&b, path.Base(traceBin), traceOut, traceErr)
	if !diagStarted(pingErr) && !diagStarted(traceErr) {
		return b.String(), fmt.Errorf("openwrt: diagnostics %q: ping: %v; %s: %v", target, pingErr, traceBin, traceErr)
	}
	return b.String(), nil
}

// diagRan reports whether a diagnostics command ran to its own end: no error,
// or a non-zero exit, which for ping and traceroute means "no answer".
func diagRan(err error) bool {
	var exit *exec.ExitError
	return err == nil || errors.As(err, &exit)
}

// errDiagNoTime: the budget was spent before a command could start.
var errDiagNoTime = errors.New("no time left")

// diagStarted reports whether a command got to run at all: it ran to its end,
// or the time limit stopped it.
func diagStarted(err error) bool {
	return diagRan(err) || errors.Is(err, context.DeadlineExceeded)
}

// writeDiagSection appends one command's output under a header, and says so
// when the command could not run or was stopped by the time limit.
func writeDiagSection(b *strings.Builder, name string, out []byte, err error) {
	b.WriteString("=== " + name + " ===\n")
	b.Write(out)
	if len(out) > 0 && out[len(out)-1] != '\n' {
		b.WriteByte('\n')
	}
	switch {
	case diagRan(err):
	case errors.Is(err, context.DeadlineExceeded):
		b.WriteString("(stopped: time limit reached)\n")
	case errors.Is(err, errDiagNoTime):
		b.WriteString("(not run: time limit reached)\n")
	default:
		b.WriteString("(could not run: " + err.Error() + ")\n")
	}
}

// tunnelEngineKind names the engine in use by what it can do, not by what it
// is called: a kernel engine exposes an OS interface (vpn.InterfaceEngine) for
// nftables to forward through, a userspace one only a Dialer. That difference
// is the whole reason the distinction is reported at all.
func tunnelEngineKind(e vpn.Engine) string {
	if _, ok := e.(vpn.InterfaceEngine); ok {
		return core.TunnelEngineKernel
	}
	return core.TunnelEngineUserspace
}

// Vitals reads only what the device knows about itself: nothing here opens a
// socket to the outside. This is the call anything on a timer must use
// (core.Vitals explains why), and it is the same reading Info() starts from —
// the difference is everything Info() adds by asking the world.
func (m *systemManager) Vitals() (core.Vitals, error) {
	v := core.Vitals{CPUPercent: m.procCPU()}
	v.MemUsed, v.MemTotal = m.procMem()
	if m.bus == nil {
		return v, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	si, err := m.bus.SystemInfo(ctx)
	if err != nil {
		// The /proc reading still stands. A sampler gets fewer fields rather
		// than an error it would have to decide about on every tick.
		return v, nil
	}
	if si.Memory.Total > 0 {
		v.MemTotal = si.Memory.Total
		v.MemUsed = si.Memory.Total - si.Memory.Available
	}
	if si.Root.Total > 0 {
		v.StorageUsed = si.Root.Used * 1024
	}
	if si.Load[0] > 0 {
		v.CPUPercent = loadToPercent(si.LoadAverage()[0])
	}
	return v, nil
}

// cachedEgress returns our public address, asking the outside world at most
// once per TTL.
//
// Measured on the router, without this: the dashboard snapshot was being
// sampled every 3 seconds, and conntrack showed a connection to the same
// public-IP service every 3 seconds, forever. A VPN gateway that continuously
// announces itself to a third party is the opposite of what it is for. One
// probe a minute is enough for a field that only changes when the ISP
// reconnects — and the live check a human asks for (ProbePath) deliberately
// does NOT use this cache.
func (m *systemManager) cachedEgress() string {
	m.wanMu.Lock()
	defer m.wanMu.Unlock()
	now := m.nowFunc()
	if m.wanIP != "" && now.Sub(m.wanAt) < m.wanTTL {
		return m.wanIP
	}
	ip := m.egress(http.DefaultClient.Do)
	if ip == "" {
		// Keep the last known answer rather than blanking the field because
		// one probe failed; but do not reset the clock, so the next call
		// tries again.
		return m.wanIP
	}
	m.wanIP, m.wanAt = ip, now
	return ip
}

// --- ubus enrichment (M1.4) ---

// enrich overlays what the device says about itself onto the /proc reading.
// Every failure here is silent on purpose: the fields it fills are extra
// detail, and losing them must not cost the operator the panel. What it does
// NOT do is invent — a field ubus could not answer stays as /proc left it, or
// empty.
func (m *systemManager) enrich(info *core.SystemInfo) {
	if m.bus == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if b, ok := m.cachedBoard(ctx); ok {
		info.Model = b.Model
		info.Kernel = b.Kernel
		info.Firmware = b.Release.Description
		if b.Hostname != "" {
			// os.Hostname() and ubus agree on a healthy device; when they do
			// not, the device's own answer is the one uci will show.
			info.Hostname = b.Hostname
		}
	}

	si, err := m.bus.SystemInfo(ctx)
	if err != nil {
		return
	}
	if si.Uptime > 0 {
		info.UptimeSec = si.Uptime
	}
	if si.Memory.Total > 0 {
		// Used = total - available, matching readMem: "free" alone counts the
		// page cache as used and would show a healthy router at 95% memory.
		info.MemTotal = si.Memory.Total
		info.MemUsed = si.Memory.Total - si.Memory.Available
	}
	if si.Root.Total > 0 {
		// ubus reports the filesystem blocks in kilobytes, unlike memory.
		info.StorageTotal = si.Root.Total * 1024
		info.StorageUsed = si.Root.Used * 1024
	}
	info.LoadAvg = si.LoadAverage()
	// A zero load is not news: it is what an idle device reports, and /proc
	// says the same. Only a nonzero answer overwrites the fallback, so a
	// reply that parsed but carries nothing cannot flatten a real reading.
	//
	// An earlier version of this comment claimed 23.05 always reports zeros
	// here where /proc does not. That was wrong, and wrong in the way
	// measurements usually are: both stands were idle. Re-measured under load
	// on 20.09.2026, ubus on 23.05 returned 180832 (= 2.76) at the same
	// moment /proc/loadavg said 2.76. The two branches agree.
	if si.Load[0] > 0 {
		info.CPUPercent = loadToPercent(si.LoadAverage()[0])
	}
}

// cachedBoard reads `system board` once per process lifetime.
func (m *systemManager) cachedBoard(ctx context.Context) (ubus.Board, bool) {
	m.boardOnce.Do(func() {
		b, err := m.bus.Board(ctx)
		if err != nil {
			return
		}
		m.board, m.boardOK = b, true
	})
	return m.board, m.boardOK
}

// --- /proc helpers ---

func readUptime() int64 {
	b, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return 0
	}
	fields := strings.Fields(string(b))
	if len(fields) == 0 {
		return 0
	}
	f, _ := strconv.ParseFloat(fields[0], 64)
	return int64(f)
}

// readMem returns used and total bytes from /proc/meminfo (used = total - available).
func readMem() (used, total int64) {
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		return 0, 0
	}
	defer f.Close()
	var memTotal, memAvail int64
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		key, val, ok := strings.Cut(sc.Text(), ":")
		if !ok {
			continue
		}
		kb, _ := strconv.ParseInt(strings.Fields(strings.TrimSpace(val))[0], 10, 64)
		switch key {
		case "MemTotal":
			memTotal = kb * 1024
		case "MemAvailable":
			memAvail = kb * 1024
		}
	}
	return memTotal - memAvail, memTotal
}

// readLoadAsCPU approximates CPU usage from the 1-minute load average over the
// CPU count. Cheap and adequate for a dashboard; a true %busy would need two
// /proc/stat samples (dashboard milestone M2).
func readLoadAsCPU() float64 {
	b, err := os.ReadFile("/proc/loadavg")
	if err != nil {
		return 0
	}
	fields := strings.Fields(string(b))
	if len(fields) == 0 {
		return 0
	}
	load1, _ := strconv.ParseFloat(fields[0], 64)
	return loadToPercent(load1)
}

// loadToPercent spreads a 1-minute load average over the CPU count and caps it
// at 100: a load of 4 on two cores is a saturated router, not 200% of one.
func loadToPercent(load1 float64) float64 {
	n := runtime.NumCPU()
	if n == 0 {
		n = 1
	}
	pct := load1 / float64(n) * 100
	if pct > 100 {
		pct = 100
	}
	return pct
}

// --- egress / http helpers ---

// egressIP fetches our public IP as plain text via the given request function
// (swap in a tunnel-dialing client to learn the tunnel egress).
func egressIP(do func(*http.Request) (*http.Response, error)) string {
	for _, url := range []string{"http://ifconfig.me/ip", "http://api.ipify.org", "http://icanhazip.com"} {
		req, _ := http.NewRequest(http.MethodGet, url, nil)
		req.Header.Set("User-Agent", "curl/8")
		resp, err := do(req)
		if err != nil {
			continue
		}
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 64))
		resp.Body.Close()
		if ip := strings.TrimSpace(string(b)); net.ParseIP(ip) != nil {
			return ip
		}
	}
	return ""
}

// egressVia resolves the public IP reached through dialer's tunnel, using a
// throwaway client whose idle connections are closed afterwards so repeated
// dashboard polls don't leak transports/goroutines.
func (m *systemManager) egressVia(d vpn.Dialer) string {
	client := tunnelClient(d)
	defer client.CloseIdleConnections()
	return m.egress(client.Do)
}

// tunnelClient builds an HTTP client whose connections dial through the tunnel.
func tunnelClient(d vpn.Dialer) *http.Client {
	return &http.Client{
		Timeout: 15 * time.Second,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				return d.DialContext(ctx, network, addr)
			},
		},
	}
}

// egressViaInterface resolves the public IP reached by binding outbound sockets
// to the named OS interface (the kernel-engine equivalent of egressVia: kernel
// tunnels have no Dialer, so we pin egress to awg0 instead). Returns "" if the
// interface can't be bound or no IP comes back.
func (m *systemManager) egressViaInterface(ifname string) string {
	dialer := &net.Dialer{
		Timeout: 15 * time.Second,
		Control: bindToTunnel(ifname),
	}
	client := &http.Client{
		Timeout: 15 * time.Second,
		Transport: &http.Transport{
			DialContext: dialer.DialContext,
		},
	}
	defer client.CloseIdleConnections()
	return m.egress(client.Do)
}

// validHost rejects shell-dangerous input for the ping exec (host or IP only).
// A leading '-' would be read as an option, and no host name starts with one;
// a ':' belongs only in an IPv6 address, not a "name:port".
// Callers trim the target first, and pass on the trimmed value.
func validHost(s string) bool {
	if s == "" || len(s) > 255 || s[0] == '-' {
		return false
	}
	if strings.Contains(s, ":") && net.ParseIP(s) == nil {
		return false
	}
	for _, r := range s {
		if !(r == '.' || r == '-' || r == ':' ||
			(r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')) {
			return false
		}
	}
	return true
}
