package api_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/veilbridge-os/veilbridge/internal/api"
	"github.com/veilbridge-os/veilbridge/internal/config"
	"github.com/veilbridge-os/veilbridge/internal/core"
	"github.com/veilbridge-os/veilbridge/internal/core/mock"
)

// failingNetwork is the mock network whose reads and local-network staging
// fail with err, and whose draft is staged/stagedErr, so each error status of
// the network operations can be reached without a router (#2).
type failingNetwork struct {
	mock.Network
	err       error
	staged    []core.ConfigChange
	stagedErr error
}

func (n failingNetwork) Interfaces() ([]core.NetworkInterface, error) { return nil, n.err }
func (n failingNetwork) WANInfo() (core.WANStatus, error)             { return core.WANStatus{}, n.err }
func (n failingNetwork) LANInfo() (core.LANStatus, error)             { return core.LANStatus{}, n.err }
func (n failingNetwork) StageLAN(core.LANConfig) ([]core.ConfigChange, error) {
	return nil, n.err
}
func (n failingNetwork) StageHandout(core.HandoutConfig) ([]core.ConfigChange, error) {
	return nil, n.err
}
func (n failingNetwork) StageReservation(core.ReservationConfig) ([]core.ConfigChange, error) {
	return nil, n.err
}
func (n failingNetwork) RemoveReservation(string) ([]core.ConfigChange, error) { return nil, n.err }
func (n failingNetwork) StageWAN(core.WANConfig) ([]core.ConfigChange, error)  { return nil, n.err }
func (n failingNetwork) StagedChanges() ([]core.ConfigChange, error)           { return n.staged, n.stagedErr }
func (n failingNetwork) DiscardStaged() error                                  { return nil }

type failingAdapter struct {
	*mock.Adapter
	network failingNetwork
}

func (a failingAdapter) Network() core.NetworkManager { return a.network }

// failingServer serves the API, with its dev spec, over a failing network.
func failingServer(t *testing.T, n failingNetwork) string {
	t.Helper()
	store := config.NewStore(filepath.Join(t.TempDir(), "config.json"))
	doc := config.Default()
	if err := doc.SetPassword(testPassword); err != nil {
		t.Fatal(err)
	}
	if err := store.Save(doc); err != nil {
		t.Fatal(err)
	}
	srv, err := api.New(failingAdapter{mock.NewAdapter(), n}, store, api.Options{Dev: true})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return ts.URL + "/api/v1"
}

// documentedStatuses reads the error statuses the spec lists for one operation.
func documentedStatuses(t *testing.T, base, method, path string) map[string]bool {
	t.Helper()
	resp, err := http.Get(base + "/openapi.json")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var spec struct {
		Paths map[string]map[string]struct {
			Responses map[string]json.RawMessage `json:"responses"`
		} `json:"paths"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&spec); err != nil {
		t.Fatal(err)
	}
	op, ok := spec.Paths[path][method]
	if !ok {
		t.Fatalf("spec has no %s %s", method, path)
	}
	out := map[string]bool{}
	for code := range op.Responses {
		out[code] = true
	}
	return out
}

// #2: a client generated from the spec has to know what a 404 from the
// network reads means. Each answer below - every one the handlers and the
// sign-in check give - is listed in the spec, and none is left to a generic
// "default".
func TestNetworkErrorStatusesAreTheDocumentedOnes(t *testing.T) {
	daemonDown := errors.New("netifd: connection refused")
	lan := map[string]any{"address": "192.168.1.1", "netmask": "255.255.255.0"}
	guest := []core.ConfigChange{{LabelKey: "wireless.guest.section"}}
	for _, c := range []struct {
		name, method, path string
		body               any
		net                failingNetwork
		want               int
	}{
		{"interfaces 401", "get", "/network/interfaces", nil, failingNetwork{}, 401},
		{"wan 401", "get", "/network/wan", nil, failingNetwork{}, 401},
		{"lan 401", "get", "/network/lan", nil, failingNetwork{}, 401},
		{"put lan 401", "put", "/network/lan", lan, failingNetwork{}, 401},
		{"interfaces 501", "get", "/network/interfaces", nil, failingNetwork{err: core.ErrNotImplemented}, 501},
		{"interfaces 502", "get", "/network/interfaces", nil, failingNetwork{err: daemonDown}, 502},
		{"wan 404", "get", "/network/wan", nil, failingNetwork{err: core.ErrNoWAN}, 404},
		{"wan 501", "get", "/network/wan", nil, failingNetwork{err: core.ErrNotImplemented}, 501},
		{"wan 502", "get", "/network/wan", nil, failingNetwork{err: daemonDown}, 502},
		{"lan 404", "get", "/network/lan", nil, failingNetwork{err: core.ErrNoLAN}, 404},
		{"lan 501", "get", "/network/lan", nil, failingNetwork{err: core.ErrNotImplemented}, 501},
		{"lan 502", "get", "/network/lan", nil, failingNetwork{err: daemonDown}, 502},
		{"put lan 400", "put", "/network/lan", lan, failingNetwork{err: errors.New("openwrt: refused")}, 400},
		{"put lan 404", "put", "/network/lan", lan, failingNetwork{err: core.ErrNoLAN}, 404},
		{"put lan 409", "put", "/network/lan", lan, failingNetwork{staged: guest}, 409},
		{"put lan 501", "put", "/network/lan", lan, failingNetwork{err: core.ErrNotImplemented}, 501},
		{"put lan 502", "put", "/network/lan", lan, failingNetwork{stagedErr: daemonDown}, 502},
	} {
		t.Run(c.name, func(t *testing.T) {
			base := failingServer(t, c.net)
			method := map[string]string{"get": http.MethodGet, "put": http.MethodPut}[c.method]
			token := ""
			if c.want != http.StatusUnauthorized {
				token = login(t, base)
			}
			resp := do(t, method, base+c.path, token, c.body)
			resp.Body.Close()
			if resp.StatusCode != c.want {
				t.Fatalf("status = %d, want %d", resp.StatusCode, c.want)
			}
			doc := documentedStatuses(t, base, c.method, c.path)
			if !doc[strconv.Itoa(c.want)] {
				t.Errorf("%s %s returns %d, but the spec lists only %v", c.method, c.path, c.want, doc)
			}
			if doc["default"] {
				t.Errorf("%s %s still documents a generic default error", c.method, c.path)
			}
		})
	}
}
