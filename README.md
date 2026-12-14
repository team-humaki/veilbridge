# VeilBridge

> A modern control panel for **OpenWrt** routers, built around VPN and
> selective routing. One clean UI instead of SSH and hand-edited configs.

VeilBridge is an open-source control plane for OpenWrt routers. It runs as a
single lightweight Go binary on the router itself and exposes a clean web UI
(Vue + Element Plus) on top of a platform-agnostic API.

The UI never talks to `uci`, `ubus`, or `nftables` directly — all OS specifics
live behind **adapters**. The goal is the feature level of a commercial router
OS, on any hardware that runs OpenWrt, plus honest domain-based tunnel routing
and proof of where your traffic actually leaves.

![VeilBridge dashboard](docs/img/dashboard.png)

## Status

🧪 **Stable: [`v0.2.0`](https://github.com/veilbridge-os/veilbridge/releases/latest).**
Recorded feature acceptances use an x86 OpenWrt VM and a Cudy WR3000S router;
Wi-Fi scenarios use the physical router. The current development bench is a
Xiaomi AX3000T on OpenWrt 25.12.5 with a local `main` build: installation,
read-only API/UI checks, autostart after a reboot and the automatic revert of an
unconfirmed change have passed there; Wi-Fi with a phone, Wake-on-LAN and recovery
from a change that cuts off management have not been accepted on that model. This
is not a published release. Released features,
unreleased work and remaining acceptance gaps are distinguished below. What changed in each version:
[`CHANGELOG.md`](./CHANGELOG.md).

**Since `v0.1`:** the tunnel comes up through the kernel
engine, `awg0` appears, and the dashboard confirms traffic egresses through it
by comparing egress IPs rather than trusting a `200 OK`.

**Since `v0.2.0`:** the platform layer — configuration changes go
through a transaction that undoes itself if nobody confirms (proven by
deliberately cutting the router's own management link and watching it come
back), device capabilities the UI branches on, a live update stream, and a
rebuilt panel with a dashboard that reports model, firmware, memory and the
flash space that actually runs out first.

The router-network screens are in it too: the uplink (connection
type, addresses, DNS servers) and the local network (router address, address
handout, lease time, and reserving an address for a device straight from the
client table). Every change is staged, shown as a before/after diff and applied
through the self-reverting transaction.

And the firewall has its own screen — what is open from the internet, port
forwards, and your own rules, added, changed, switched off, reordered and
removed through the same self-reverting transaction; a rule that could never
act where it would land is refused, naming the rule in the way.

![VeilBridge firewall screen](docs/img/firewall.png)

Static routes have their own screen too (menu: Network rules → Static routes).
Each route says whether it is working — by the device's routing table, not by
its settings — and why not, when that can be told. A route the router's
network service would accept and then silently not use, or one that would take
over somebody else's route, is refused at its field, with a one-click fix
where there is one.

![VeilBridge static routes screen](docs/img/routes.png)

And if a confirmed change still cuts you off, `veilbridged -restore-network`
puts the network settings back from ssh, a console or failsafe mode:
[getting back into a router](docs/emergency-access.md).

No published release has the devices or Wi-Fi screens yet. On `main`, for
`v0.3`, the devices list, internet block and schedule, traffic counters and
main-network and guest Wi-Fi settings are implemented (below).
Keep LuCI around for those features when running a release. See [Install](#install)
for the release binaries and the [roadmap](#roadmap) for what is next.

## Features (v0.1)

- **Import VPN configs** — AmneziaWG config files (obfuscation params included)
- **Exit node list** — your gateways with live handshake status
- **One-click exit switch** — change the active exit node from the UI
- **Dashboard** — WAN IP, tunnel egress IP, tunnel status, CPU / RAM / uptime
- **Routing control** — choose which domains/subnets go through the tunnel vs direct (nftables).
  ⚠️ **In released versions it does not route traffic.** A subnet rule marks
  the traffic but nothing routes the mark, so it does not go through the
  tunnel. `main` routes it since #47, with a rules screen that shows what each
  rule does (not released yet, [#47](https://github.com/veilbridge-os/veilbridge/issues/47));
  domain rules are only recorded and wait for DNS interception (`v0.4`). The
  path check and the dashboard's egress address measure the tunnel itself, not
  the traffic of your devices. Until the fix the panel stops claiming otherwise
  ([#49](https://github.com/veilbridge-os/veilbridge/issues/49))
- **Tunnel-egress checks** — compare the egress IP of a socket sent through
  the tunnel with the direct IP, not just `200 OK`; this does not prove
  that a LAN device or a routing rule takes that path. On `main` the API asks
  the router's routing which way a device's traffic to an address would go,
  marked the way the rules mark it (`POST /routes/probe`; the firewall and
  marks set by other packages are not part of the answer), and the rules
  screen asks it for any address or site name ([#47](https://github.com/veilbridge-os/veilbridge/issues/47))
- **13 languages** — UI localized (full en/ru, the rest fall back to English)

### Added in `v0.2`

- **Safe apply** — a dangerous change is applied with a confirmation window; no
  confirmation, and the device restores the previous settings by itself
- **Capabilities** — the panel hides what the hardware cannot do and says why,
  instead of showing empty sections (a board with no radio has no Wi-Fi menu)
- **Live updates** — one event stream instead of polling ten tiles
- **Device vitals** — model, firmware, kernel, load, memory and writable space,
  with a short history kept in RAM only (nothing is written to flash)
- **Internet (uplink) screen** — DHCP, static or PPPoE, staged, shown as a diff
  in the panel's own words, then applied through the same transaction; if the
  panel stops answering mid-change, it says so instead of waiting silently
- **Local network screen** — router address, address handout and lease time,
  the clients currently holding an address, and reserved addresses
- **Firewall screen** — what is open from the internet, port forwards, your own
  rules in the order the router runs them; firmware rules read-only
- **Settings search** — finds a section by the words people use for it
  ("port forwarding", "NAT", "DHCP", "PPPoE")
- **Static routes screen** — each route's real state, taken from
  the router's routing table, and why a route is not working
- **Emergency command** — `veilbridged -restore-network` undoes a
  confirmed network change that cut you off ([how](docs/emergency-access.md))

### On `main`, for `v0.3`

- **Devices screen** — who is on the network now, who is new, how each is
  connected; names you give are kept by the panel, never published in DNS
- **Turn off internet for a device** — IPv4 and IPv6, through the same
  confirmation window; the panel says first where the block stops (other
  devices at home stay reachable) and warns when it is the device you are on
- **Internet schedule per device** — "weekdays 22:00–07:00", in the router's
  local time; the panel shows the router's clock and says when it is not
  checked against the internet
- **Wake up a device on a cable** — Wake-on-LAN sent by the router itself;
  the packet is verified, but waking a real sleeping computer on the reference
  router is still awaiting hardware acceptance ([#55](https://github.com/veilbridge-os/veilbridge/issues/55))
- **Traffic per device and "who uses the most"** — counted by the router in
  memory only, labelled since when; with flow offloading enabled, the panel
  warns that part of the traffic bypasses the counters
- **Main-network Wi-Fi settings** — name, password, security, a QR code made
  in the browser, radio on/off, channel, width and country. Radio changes use
  the confirmation window; name/password/security changes apply at once after
  a warning and showing the new password/QR, without automatic revert
- **Guest Wi-Fi** - a separate network on every radio: internet yes, home
  devices, the panel and private addresses above the router no, guests apart from
  each other; made, turned off and removed through the apply bar, with a QR
  code for guests

The devices and Wi-Fi epic is still open: real-machine Wake-on-LAN acceptance
([#55](https://github.com/veilbridge-os/veilbridge/issues/55)) remains. The
guest network was accepted with two phones on the air
([#58](https://github.com/veilbridge-os/veilbridge/issues/58)). None of the
features in this section has shipped in a release yet.

## Roadmap

| Version | Highlights | Status |
| --- | --- | --- |
| `v0.1` | AmneziaWG engine, own routing, dashboard, OpenWrt adapter | ✅ released |
| `v0.2` | Platform layer (uci/ubus) with safe apply + rollback, capabilities, live updates, rebuilt panel, router network | ✅ released (`v0.2.0`): uplink, local network/DHCP, firewall, static routes, emergency access |
| `v0.3` | Devices & Wi-Fi; exit-node policies, health-check failover; VPN connections for two purposes — an internet exit, or access to a network such as your workplace's (WireGuard, OpenVPN), several at once; rules that really send traffic into the tunnel; first firmware image with a first-run wizard; signed package feed | 🟡 in progress: devices and Wi-Fi; subnet rules routed into the tunnel, with their screen (on `main`) |
| `v0.4` | FakeIP and domain routing; DNS with per-device profiles and filters | planned |
| `v0.5+` | App platform and market (VLESS/Xray, auto-bypass as apps), VPN servers, QoS, remote access | planned |

Live plan: the [VeilBridge Roadmap](https://github.com/orgs/veilbridge-os/projects/1)
board and the [milestones](https://github.com/veilbridge-os/veilbridge/milestones)
— one per version, with epics and tasks. There are no dates on purpose: a
version ships when its milestone is done and proven on a router. How releases
are cut: [`RELEASING.md`](./RELEASING.md).

## Architecture

```text
   Web UI (Vue + Element Plus)
            │  REST / JSON
            ▼
   veilbridged  (single Go binary)
   ├─ Router Core API        ← the only contract the UI sees
   ├─ embedded UI (go:embed)
   ├─ managers (interfaces)  ← VPN / Routing / Network / System
   ├─ apply transaction      ← snapshot → commit → confirm or auto-revert
   └─ VPN engine             ← AmneziaWG: kernel TUN + userspace fallback
            │
            ▼
      OpenWrt adapter     ← uci / ubus / nftables / procd live here only
```

The adapter boundary is not decoration: it is what keeps `uci` out of the API
and the UI, and it is where a second platform would plug in if the project ever
needs one.

## Tech stack

- **Backend / agent:** Go (single static binary, cross-compiled for x86 / ARM)
- **Frontend:** Vue 3 + Element Plus (built to static assets, embedded into the binary)
- **VPN:** [amneziawg-go](https://github.com/amnezia-vpn/amneziawg-go) (MIT);
  [Xray-core](https://github.com/XTLS/Xray-core) (MPL-2.0) is planned as a
  separate market app on the public SDK from v0.5, not embedded in today's daemon

## Install

The recommended install uses the OpenWrt package from the
[latest release](https://github.com/veilbridge-os/veilbridge/releases/latest).
It includes the static binary with its web UI, the service and the target's
package dependencies; standalone binaries are also published.

Run this **on the router** (`ssh root@192.168.1.1`):

```sh
wget -qO- https://raw.githubusercontent.com/veilbridge-os/veilbridge/main/scripts/install.sh | sh
```

The script picks the build for your CPU **and for your package manager**,
verifies its SHA-256 checksum, installs it, and checks that the installed
binary is exactly the released one. OpenWrt 25.12 replaced `opkg` with `apk`, so
releases from `v0.1.2` on ship both formats: `.ipk` for 24.10 and earlier,
`.apk` for 25.12 and later.

It installs the latest **stable** release. To install a specific version, a
pre-release, or to go back to an older version on purpose:

```sh
wget -qO- https://raw.githubusercontent.com/veilbridge-os/veilbridge/main/scripts/install.sh | VB_VERSION=v0.2.0 sh
wget -qO- https://raw.githubusercontent.com/veilbridge-os/veilbridge/main/scripts/install.sh | VB_VERSION=v0.1.2 VB_ALLOW_DOWNGRADE=1 sh
```

Prefer to do it by hand? That is the same two steps:

```sh
# x86_64 -> amd64, aarch64 -> arm64
ARCH=arm64
# OpenWrt <= 24.10: EXT=ipk. OpenWrt >= 25.12: EXT=apk.
EXT=$(command -v apk >/dev/null && echo apk || echo ipk)
BASE=https://github.com/veilbridge-os/veilbridge/releases/latest/download

wget -O "veilbridge_$ARCH.$EXT" "$BASE/veilbridge_$ARCH.$EXT"
wget -O SHA256SUMS "$BASE/SHA256SUMS"
# busybox sha256sum has no --ignore-missing: check exactly the one line,
# otherwise you verify nothing and never notice.
grep " veilbridge_$ARCH.$EXT$" SHA256SUMS > one.sum && sha256sum -c one.sum

# apk: the file is not signed by a repository key (a signed feed is on the
# roadmap), so it has to be allowed explicitly — the checksum above is the
# guarantee that matters.
[ "$EXT" = apk ] && apk add --allow-untrusted "./veilbridge_$ARCH.apk" \
                 || opkg install "./veilbridge_$ARCH.ipk"
```

The package installs `/usr/bin/veilbridged`, a procd service
(`/etc/init.d/veilbridge`, enabled on boot) and an owner-only `/etc/veilbridge`.
Finish the two steps it prints:

```sh
veilbridged -set-password '<choose-a-password>'
/etc/init.d/veilbridge start
```

Then open `http://<router-ip>:8080/`. Installing a newer file upgrades in place,
keeping your nodes and settings and restarting the service; removing the package
(`apk del veilbridge` / `opkg remove veilbridge`) stops it and leaves
`/etc/veilbridge` alone, because it holds your VPN private keys.

**Requirements on the target:** OpenWrt with `kmod-tun` (for `/dev/net/tun`) and
`nftables` — both pulled in as package dependencies. Measured on the router
below, with the panel idle: **10 MB RSS** for the daemon and **~12 MB of
overlay storage** for the package, so an 8/64 MB device will not fit it, and on
a 128 MB device the panel alone takes about a quarter of the writable space.
Standalone binaries are published too, for people who would rather not use a
package. A signed package feed and ready-made firmware images are on the
roadmap.

Tested on real hardware: a Cudy WR3000S v1 (MediaTek MT7981B, 256 MB RAM,
aarch64) running OpenWrt 24.10.8 (`opkg`) and 25.12.5 (`apk`).

**Locked yourself out?** A network change you did not confirm undoes itself.
For one you did confirm, `veilbridged -restore-network` puts the network
settings back from before it — over ssh, on a console, or from OpenWrt's
failsafe mode: [getting back into a router](docs/emergency-access.md).

## Building

Builds with **Go 1.27.5** (with the default `GOTOOLCHAIN=auto`, Go 1.21 or
newer fetches the version `go.mod` names by itself) and needs **Node 22.18+**
for the UI. The binary is pure Go (`CGO_ENABLED=0`),
so it cross-compiles to any target without a C toolchain.

```bash
# API-only daemon (no embedded UI)
go build -o veilbridged ./cmd/veilbridged

# With the embedded web UI — build the frontend first, then tag the Go build:
( cd web && npm ci && npm run build )
go build -tags ui -o veilbridged ./cmd/veilbridged

# Cross-compile a static binary for a router (linux/arm64):
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -tags ui -o veilbridged ./cmd/veilbridged
```

The daemon refuses to start on a host that is not OpenWrt (it looks for
`/etc/openwrt_release`) — it manages the router's firewall and routing, and
guessing about a host managed by something else is how you lock yourself out.
Use `-demo` to run the panel anywhere.

## Running

```bash
# First run: set the admin password (stored bcrypt-hashed, never in plaintext)
./veilbridged -set-password 'choose-a-password'

# Start the daemon — serves the API and (with -tags ui) the dashboard on one port
sudo ./veilbridged -listen 0.0.0.0:8080
```

Root is needed to bring the tunnel up (creating the `awg0` interface and writing
nftables rules). On the router you are already root, so drop the `sudo`. Then
open `http://<router-ip>:8080/` and sign in.

### Trying it without a router

`-demo` serves sample data from an in-memory adapter — no root, no tunnels and
nothing touched on the host. It is also the only way to run the panel on a
non-OpenWrt machine (your laptop), which makes it the normal mode for UI work:

```bash
./veilbridged -config /tmp/demo.json -set-password 'demo-password'
./veilbridged -demo -config /tmp/demo.json -listen 127.0.0.1:8099
```

The screenshots above are captured from exactly this mode by
[`scripts/screenshots.mjs`](./scripts/screenshots.mjs), so every address in them
is from the documentation ranges reserved by RFC 5737.

> **Security note:** the panel speaks plain HTTP today — run it on a trusted LAN
> or behind a TLS-terminating reverse proxy. Built-in TLS is on the roadmap.

## Contributing

Contributions are welcome. The architecture is hexagonal — `api → core ← adapters` —
so adding a VPN engine or a platform means implementing an interface, not touching
the core. See [`CONTRIBUTING.md`](./CONTRIBUTING.md) and the per-package `README.md`
files under `internal/`.

## License

[MIT](./LICENSE). The `veilbridged` binary also contains third-party software
under MIT, BSD and Apache-2.0 licenses; their texts are in
`THIRD_PARTY_NOTICES`, attached to every release and installed by the package
into `/usr/share/doc/veilbridge/`.
