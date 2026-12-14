package openwrt

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/veilbridge-os/veilbridge/internal/config"
	"github.com/veilbridge-os/veilbridge/internal/core"
	"github.com/veilbridge-os/veilbridge/internal/routing"
)

// routingManager persists rules in the config store and renders/applies them via
// internal/routing (nftables). SetRules replaces the whole set declaratively (D-4).
type routingManager struct {
	mu    sync.Mutex
	store *config.Store
	// lan names the local network's interfaces, the only ones whose traffic
	// is marked (#47). Nil in tests that only validate rules.
	lan func() ([]string, error)
	// retry is how long applyUntilDone waits between attempts, and attempt
	// what it repeats (Apply when nil); tests change both.
	retry   time.Duration
	attempt func() error
	// ensure puts the tunnel's routing rules in place, the refusal included.
	// Marking without them sends marked traffic out by the uplink, so Apply
	// marks nothing unless it succeeds (#47). Nil in tests that do not route.
	ensure func() error

	// What the rules screen needs from the rest of the adapter (#47); nil in
	// tests that do not ask for the status.
	//
	// verify checks on the device that the tunnel's routing is in place
	// now; marking that the marking table is loaded.
	verify  func() error
	marking func() error
	// refusal is why rules through the connection cannot work at all with
	// this engine, or nil.
	refusal func() error
	// conn describes the connection rules through the connection use.
	conn func() core.RulesConnection
	// probe answers where traffic to an address goes (route_probe.go).
	probe *routeProber

	// applied is the rule set the last successful Apply put in place (nil
	// before one), lastErr the last Apply's error. The status and the probe
	// go by what is in place, not by what is saved: saving a rule does not
	// apply it.
	applied []core.RouteRule
	lastErr error
	// ingress are the interfaces the applied set marks traffic from: where
	// the path checks ask the kernel about a device's packet arriving.
	ingress []string
	// statePath keeps the applied set and its ingress where the marking
	// table lives as long: in memory (tmpfs), gone at a reboot like the
	// table. A restarted panel reads it back while the table is still
	// loaded and marking, instead of reporting nothing applied. Empty in
	// tests that do not keep it.
	statePath string
	// load gives the device a rendered set (nft); tests replace it.
	load func(ctx context.Context, g routing.Generator, rules []core.RouteRule) error
}

func newRoutingManager(store *config.Store) *routingManager {
	return &routingManager{store: store, retry: 30 * time.Second}
}

// applyUntilDone repeats Apply until it succeeds. At start, a failed attempt
// (the interfaces not up yet, nft busy) would otherwise leave the saved rules
// unmarked for good, and the traffic they send to the tunnel leaving by the
// uplink once the tunnel is up (#47). Applying is idempotent, so a person's
// own apply in between does no harm.
func (m *routingManager) applyUntilDone() {
	attempt := m.attempt
	if attempt == nil {
		attempt = m.Apply
	}
	for {
		err := attempt()
		if err == nil {
			return
		}
		log.Printf("routing: could not apply the routing rules, retrying in %s: %v", m.retry, err)
		time.Sleep(m.retry)
	}
}

// gen builds the generator for the live router. Validation does not need the
// interfaces, so a placeholder stands in when only checking rules.
func (m *routingManager) gen(validateOnly bool) (routing.Generator, error) {
	if validateOnly || m.lan == nil {
		return routing.Generator{Ingress: []string{"lan"}}, nil
	}
	ifaces, err := m.lan()
	if err != nil {
		return routing.Generator{}, err
	}
	return routing.Generator{Ingress: ifaces}, nil
}

func (m *routingManager) ListRules() ([]core.RouteRule, error) {
	doc, err := m.store.Load()
	if err != nil {
		return nil, err
	}
	return doc.Routes, nil
}

func (m *routingManager) SetRules(rules []core.RouteRule) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	// Validate by rendering before persisting — a bad CIDR fails here, not on Apply.
	g, _ := m.gen(true)
	if _, err := g.Render(rules); err != nil {
		return err
	}
	doc, err := m.store.Load()
	if err != nil {
		return err
	}
	doc.Routes = rules
	return m.store.Save(doc)
}

func (m *routingManager) Apply() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	rules, ingress, err := m.applyLocked()
	if err == nil {
		m.applied = append([]core.RouteRule{}, rules...)
		m.ingress = ingress
		m.saveApplied()
	}
	m.lastErr = err
	return err
}

func (m *routingManager) applyLocked() ([]core.RouteRule, []string, error) {
	doc, err := m.store.Load()
	if err != nil {
		return nil, nil, err
	}
	if m.ensure != nil {
		if err := m.ensure(); err != nil {
			return nil, nil, fmt.Errorf("openwrt: the tunnel's routing rules are not in place, so nothing is marked: %w", err)
		}
	}
	g, err := m.gen(false)
	if err != nil {
		return nil, nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	load := m.load
	if load == nil {
		load = func(ctx context.Context, g routing.Generator, rules []core.RouteRule) error {
			return g.Apply(ctx, rules)
		}
	}
	return doc.Routes, g.Ingress, load(ctx, g, doc.Routes)
}

// appliedStatePath is where the applied set is kept between runs of the
// panel: /tmp is in memory on OpenWrt, cleared by a reboot with the table.
var appliedStatePath = "/tmp/veilbridge-routing.json"

// appliedState is what statePath holds.
type appliedState struct {
	Rules   []core.RouteRule `json:"rules"`
	Ingress []string         `json:"ingress"`
}

func (m *routingManager) saveApplied() {
	if m.statePath == "" {
		return
	}
	// Written aside and renamed: a panel stopped halfway leaves the old
	// file whole, never a cut one.
	b, err := json.Marshal(appliedState{Rules: m.applied, Ingress: m.ingress})
	tmp := m.statePath + ".new"
	if err == nil {
		err = os.WriteFile(tmp, b, 0o600)
	}
	if err == nil {
		err = os.Rename(tmp, m.statePath)
	}
	if err != nil {
		log.Printf("routing: could not keep the applied rules for a restart: %v", err)
	}
}

// loadApplied takes back the set a previous run of the panel applied, if
// its marking table is still loaded: that set marks the devices' traffic
// until the next apply succeeds.
func (m *routingManager) loadApplied() {
	if m.statePath == "" {
		return
	}
	b, err := os.ReadFile(m.statePath)
	if err != nil {
		return
	}
	var st appliedState
	if json.Unmarshal(b, &st) != nil || st.Rules == nil {
		return
	}
	if m.marking != nil && m.marking() != nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.applied == nil {
		m.applied, m.ingress = st.Rules, st.Ingress
	}
}

// nftTableInPlace checks that the marking table is loaded: something else
// (a full ruleset flush) may have removed it since the last apply. Terse
// (-t): the sets' elements are not printed, and the screen asks often.
func nftTableInPlace(run commandRunner) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := run(ctx, nftProgram, "-t", "list", "table", "inet", routing.TableName); err != nil {
		return fmt.Errorf("the marking table is not loaded: %w", err)
	}
	return nil
}

// inPlace reports the rule set in place on the device now, as the status
// needs it.
func (m *routingManager) inPlace() core.RoutingState {
	m.mu.Lock()
	applied, lastErr := m.applied, m.lastErr
	m.mu.Unlock()

	rs := core.RoutingState{Applied: applied}
	var refusal error
	if m.refusal != nil {
		refusal = m.refusal()
	}
	// The refusal and the last apply's error are told apart: an engine
	// that cannot route into the connection does not hide why an apply
	// failed.
	if refusal != nil {
		rs.Refusal = refusal.Error()
	}
	switch {
	case errors.Is(lastErr, errNoLANZone) && applied == nil && rs.Refusal == "":
		// Nothing was ever marked: the device cannot route into the
		// connection. After a set was applied, the same error leaves that
		// set in place and marking, like any failed apply below; next to
		// the engine's own refusal it is said as the apply's error.
		rs.Refusal = lastErr.Error()
	case lastErr != nil:
		// nft loads a set atomically: the one applied before is still in
		// place, and the checks below say whether it still is.
		rs.ApplyErr = lastErr.Error()
	}
	if applied == nil {
		return rs
	}
	// Both are read from the device; either may have gone since the apply.
	var problems []string
	rs.Marked = true
	if m.marking != nil {
		if err := m.marking(); err != nil {
			rs.Marked = false
			problems = append(problems, err.Error())
		}
	}
	if m.verify != nil {
		if err := m.verify(); err != nil {
			problems = append(problems, err.Error())
		}
	}
	rs.Err = strings.Join(problems, "; ")
	return rs
}

// markedBy is the rule set whose marks the devices' traffic carries now, and
// the interfaces it marks traffic from: the applied set while its marking
// table is loaded, whatever the routing below does with the marks (that, the
// kernel answers in the probe).
func (m *routingManager) markedBy() ([]core.RouteRule, []string) {
	m.mu.Lock()
	applied, ingress := m.applied, m.ingress
	m.mu.Unlock()
	if applied == nil {
		return nil, ingress
	}
	if m.marking != nil && m.marking() != nil {
		return nil, ingress
	}
	return applied, ingress
}

// Status gives every rule its state as the device reports it (#47): the set
// in place now, checked on the device, against the saved rules; where the
// kernel sends a rule's addresses; and the connection rules through it use.
func (m *routingManager) Status() (core.RulesStatus, error) {
	rules, err := m.ListRules()
	if err != nil {
		return core.RulesStatus{}, err
	}
	conn := core.RulesConnection{State: core.ConnectionNone, HandshakeAgeSec: -1}
	if m.conn != nil {
		conn = m.conn()
	}
	rs := m.inPlace()
	var lookup core.PathLookup
	if m.probe != nil {
		m.mu.Lock()
		ingress := m.ingress
		m.mu.Unlock()
		lookup = m.probe.view(ingress).Lookup
	}
	return core.EvaluateRules(rules, conn, rs, lookup), nil
}

// Probe answers where traffic of a device on the network to target goes,
// marked the way the devices' traffic is marked now (a saved, unapplied rule
// marks nothing). Where the mark leads - the connection, the refusal, or
// nowhere special - is the kernel's answer, not the panel's guess.
func (m *routingManager) Probe(target string, port int) (core.RouteProbe, error) {
	if m.probe == nil {
		return core.RouteProbe{}, fmt.Errorf("openwrt: probing a path is not available on this build: %w", core.ErrNotImplemented)
	}
	rules, ingress := m.markedBy()
	out, err := m.probe.Probe(target, port, rules, ingress)
	if err != nil || out.Rule == nil {
		return out, err
	}
	// The rule in place, named by its saved ID: an ID in the set in place
	// may since have been given to another rule. None when it was deleted
	// and not applied yet.
	saved, _ := m.ListRules()
	out.Rule.ID = core.SavedID(*out.Rule, saved)
	return out, nil
}
