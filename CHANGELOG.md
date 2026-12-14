# Changelog

What changed for a person running VeilBridge on a router. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and versions follow
[semantic versioning](https://semver.org/); how releases are planned and cut is
in [`RELEASING.md`](./RELEASING.md). Each release also has written notes in
[`docs/release-notes/`](./docs/release-notes/).

## [Unreleased]

### Added
- **Devices on the local network, in the API** (`GET /api/v1/devices`, #51) —
  one list from the DHCP leases, the neighbour table, the access points and
  the bridge: for each device its hardware address, the name it gave itself,
  its addresses (IPv4 and IPv6), how it is connected (cable, or Wi-Fi band and
  signal), whether it is online now or how long ago it was last heard, and
  whether it uses a private (changing) hardware address. A device still
  knocking on the Wi-Fi with an old password is not online. "Last heard" is kept
  in memory only, so it starts over when the panel restarts, and the answer
  says for how long the panel has been watching. Give a device a name, mark
  devices as known (a device is *new* until you do), or forget one — these are
  the panel's own notes, kept in its settings and never published in DNS.
  Going back to `v0.2` drops the notes.
- **Devices screen** (menu: Local network → Devices, #52): who is online out of
  how many, how many are new and how many have no name, before the list is
  read; new devices first and lit. Each row says how the device is connected
  in words ("Wi-Fi 5 GHz · good signal", "cable", "last online 2 hours ago"),
  its address and MAC address, and whether it uses a private address. Name a
  device right in its row, mark one or all new devices as known, reserve or
  release its address (through the apply bar), open the details (IPv6
  addresses, the signal in dBm, what a private address means) or forget it.
  Search by name, address or MAC address; pages of twenty when the list is
  longer; on a phone every device is a card. A board without a radio has no
  Wi-Fi filter.
- **Turn off internet for a device** (#53): from its row or its details. Before
  the change goes to the apply bar the panel says where the block stops: the
  device loses the internet through the router, but still reaches other
  devices at home, because the switch connects them without the router. It
  warns when the device uses a private address it may change, and when it is
  the device you are using right now (the panel stays reachable from it). Like
  any firewall change it has to be confirmed, or the router undoes it. The
  block covers IPv4 and IPv6, is one rule per device in the router's firewall
  settings (visible in LuCI), and a blocked device stays on the list while it
  is away. The list marks the device the panel is used from ("you are here").
- **An internet schedule per device** (#54): the days, and from — to ("weekdays
  22:00–07:00"). The days are the evenings a window starts on, so Friday 22:00 to
  07:00 runs into Saturday morning. The times are the router's local time. The
  new "Internet" column says whether a device has internet now and when that
  changes, by the router's clock. Next to the schedule the panel shows the
  router's time and time zone. When that clock has not been checked against
  the internet since the router started, the panel says so, and says that the
  schedule acts on it anyway. Like a block, a schedule goes through the apply
  bar and the confirmation window. A block wins over a schedule.
- **Wake up a device** (#55): for a device that is away and was last on a
  cable, the router sends the Wake-on-LAN packet itself (no extra package) on
  the local network only. It acts at once, since it changes no settings. The
  panel says the signal was sent, not that the device woke: the row turns
  online if it does. A device last seen on Wi-Fi says "only over a cable".
  Packet delivery is verified; waking a real sleeping computer on the
  reference router is still awaiting hardware acceptance (#55 remains open).
- **Traffic per device** (#56): received and sent, counted by the router
  itself over IPv4 and IPv6 and kept in its memory only (nothing written to
  flash), so a reboot starts it over. The count shows in each device's row,
  and the devices can be sorted by it. The screen says the traffic is counted
  "since the router started", or only for the last so long when the panel
  began counting later. With flow offloading on, most traffic bypasses the
  counters, and the panel says the numbers are too low. On the dashboard,
  "Who uses the most" lists the top five from the same counters. The counting
  is a table of the panel's own in the router's firewall; fw4's rules are not
  touched.
- **Wi-Fi in the API** (#57): `GET /wifi` — the networks (one network when the
  radios share a name, password and security), each radio's band, channel
  (set, and the one it transmits on now), width, the channels its country
  allows, how many devices are connected, and how the caller is connected.
  Passwords are not in that answer; `GET /wifi/networks/{id}/password` gives
  one when asked. A radio edit (on or off, channel, width) and the Wi-Fi
  country go through the apply bar and its confirmation window. A network's
  name, password and security are applied at once, without a confirmation
  window: phones that saw the new password refused do not come back when the
  old one is restored, so an automatic revert would not help anybody. It is
  refused while other changes wait in the draft. Security is offered as
  WPA2 or WPA2/WPA3.
- **Wi-Fi screen** (menu: Local network → Wi-Fi, #57): the main network with
  its name, security, the password behind "Show" and a QR code to join by
  camera (made in the browser, printable); each radio with the channel it is
  on, the width and how many devices are connected; the country. How you are
  connected is at the top, and every warning names it. Changing a radio goes
  into the draft and through the apply bar; if you are on that band, the
  dialog says the connection will drop for a few seconds. Changing the name or
  the password first shows the new password and its QR code and says who will
  be disconnected — you too, if you are on that network — then applies at once
  with no automatic revert. It is refused while other changes wait in the
  draft. Without a country, only channels 36–48 are offered on 5 GHz, and the
  screen says so. A router without Wi-Fi has no such menu item.
- **Guest Wi-Fi** (on the Wi-Fi screen, #58): one action makes a separate
  network for guests on every radio (6 GHz aside: it allows WPA3 only). Guests
  get the internet; your home devices, this panel and private addresses above
  the router (IPv4 and local IPv6 of a home router in front of this one) are
  closed to them, and guests
  on 2.4 and 5 GHz cannot see each other. Making, turning off and removing it
  go through the apply bar as one row; its password changes like the main
  network's. If the home network takes the whole IPv6 prefix, making it
  renumbers the home network's IPv6 once, and the apply bar says so in a row
  of its own. The card shows a QR code and a printable sheet for guests. Where
  guests could not be kept apart (a firewall rule from every zone, the
  internet connection in the same zone as the home network, no NAT for every
  network) the panel says why and does not make one; a protection changed
  later outside the panel is named on the card. A guest network made by hand
  in LuCI is shown as it is and left alone. API: `guest` in `GET /wifi`, and
  `POST`/`PUT`/`DELETE /wifi/guest`.
- **Routing rules screen** (#47): send a network through the VPN connection or
  keep it direct, and see what each rule does right now. The state is the
  first thing in a row and it is the router's own answer: working, partly
  (with which addresses go where), blocked, overridden, not applied; each with
  the reason and what to do about it. The connection the rules use is named by
  facts: running, and when its server last answered. A new rule starts with
  what you want (a network through the VPN, the whole internet through the
  VPN, or a network kept direct) and says what happens if the connection
  stops before you save. A field above the list answers where traffic to an
  address or a site name goes, and which rule decides it; with no rules yet,
  the screen shows the three steps to the first one. Rules apply at once.
  "The whole internet" covers IPv4 only for now; domain rules stay listed and
  wait for the domain filter.
- **What each routing rule does now, and where an address goes, in the API**
  (#47, for the rules screen): `GET /api/v1/routes/status` gives every rule
  its state as the router has it: through the connection, directly, refused
  (blocked) because the connection is down or none is chosen, taken by
  another rule, partly, or waiting to be applied. For a rule in place, the
  panel asks the router's own routing where a device's packet to a few
  addresses of the rule's network goes, marked the way the rules mark it
  (listed in the answer); the state is that answer, so the connection's own
  networks and routing policies by incoming interface or source are in it.
  Not in it: marks other packages put on the same packet (mwan3, pbr) and the
  firewall, which the routing question does not go through. What is wrong with
  the routing as a whole (the router cannot route into the connection, the
  rules were removed by something else) is said once, above the list, while
  each rule shows what the router does meanwhile. The connection is described
  by facts: chosen, running, when it last heard its server.
  `POST /api/v1/routes/probe` checks one address or name: which rule decides
  it, where the router sends a device's packet to it (through the connection,
  directly, or refused), and, trying it from the router itself, the address
  it leaves with and whether it answered on a port. When the router has no
  route to the address at all, the answer says so (`noRoute`) instead of
  calling it "directly". An address of the router itself is refused at the
  field, like the addresses it keeps to itself: traffic to it is not routed.

### Changed
- The local network screen no longer lists the devices: it shows how many are
  online and reserved, with a way to the devices screen — two lists of the same
  devices would drift apart.
- "Data from" next to a screen's title is written in the panel's language
  (it followed the browser's, e.g. "08:22 PM" in a Russian panel).
- Guests are not on the devices screen (#58): turning off a device's internet
  and its schedule apply to the home network, so for a device on the guest
  network they are refused with the reason. Their number is on the guest
  network's card.
- Edits that go into the draft wait for each other and for an apply in
  progress instead of interleaving; while a guest network waits in the draft,
  other edits are refused until it is applied or discarded.
- Built with Go 1.27.5 (was 1.26.4), and the direct Go modules and the panel's
  packages are at their current versions. That includes the network stack of
  the userspace engine (gVisor), used on routers without `kmod-tun`: a new test
  checks the addresses it answers on and a connection through it, and it has
  not carried a live tunnel on this version yet. The binary starts and serves
  the panel on OpenWrt 23.05 (x86-64) and 25.12 (arm64). TypeScript stays at
  5.9: the API type generator does not take 6 or 7.
- The OpenAPI description types the `id` of an event in the `/events` stream as
  an integer or a string (the huma library that generates it now allows both;
  the stream itself is the same).

### Fixed
- **A subnet rule "through the tunnel" now sends the traffic through the
  tunnel** (#47). Until now it marked the packets and nothing routed the mark,
  so the traffic left by the uplink, and devices on the local network could
  not reach the tunnel at all (the router's firewall refused it). The tunnel
  now has its own routing table: the networks of a connection are reachable
  from the whole local network (under the router's address), and only traffic
  a rule sends there leaves by a connection to the internet. When the
  connection is down, traffic a rule sends to it is refused instead of
  quietly leaving by the provider, as with a Keenetic policy that holds one
  connection. On a router that runs the connection as a program (no
  `kmod-tun`), there is nothing to send that traffic into, so it is refused
  too; before, it left by the provider. This works on OpenWrt 23.05 with
  BusyBox `ip` as well.
- **Routing rules apply when one network is inside another with the same
  target** (#47): "everything through the tunnel" together with one network
  through it, or the same network twice, made the router refuse the whole set
  of rules. The inner network changes nothing, so it is left out of what the
  router is given.
- **The tunnel comes back after the panel restarts** (#47). The panel did not
  bring the active node up again when it started, and it restarted on its own
  after a change of the network settings that followed an import or an
  activation, so the tunnel silently stayed down. It also stops at once now,
  instead of being killed after five seconds.
- "In the network now" on the local network screen counted address leases, so
  a phone that left an hour ago was still counted there while the devices
  screen showed it away (#60). Both screens now count the same devices — the
  ones the access points and the bridge hear — and say "nobody" instead of
  "0 devices".
- A long IPv6 address ran over the next column on the dashboard, the devices,
  firewall and static routes screens; it now wraps inside its cell. On the
  static routes screen an address that does not fit breaks before its prefix
  length ("/24"), and a gateway no longer runs over the next column at laptop
  widths. On a phone the search in the header is an icon button. The router's
  name in the header stays on one line, with an ellipsis when it is too long.
- **The API description lists the errors of the network reads** (#2,
  contributed in #5). `GET /network/wan` and `GET /network/lan` answer 404 when
  the router has no uplink or no local network, but the description only had a
  generic error, so a client generated from `api/openapi.yaml` could not tell
  "no uplink" from "no such address". It now lists 404, 501 and 502 for both,
  501 and 502 for `GET /network/interfaces`, and 400, 404, 409, 501 and 502 for
  `PUT /network/lan`; 401 (not signed in) for all four. The API framework adds
  500 to each, and 422 to the `PUT`. A test makes each answer the panel's code
  gives happen and checks that the description lists it.
- **Diagnostics runs a traceroute too** (#1, contributed in #4). It promised
  ping and traceroute but ran only ping, so an unreachable host never showed
  where the packets stop. After four pings it now traces up to eight hops
  (`traceroute6` for an IPv6 address), and both share the same 15 seconds. A
  host that does not answer is a result, not an error: the answer carries both
  outputs, where before it was an error with no output at all. When nothing
  answers, ping gives up one second after its last packet instead of ten,
  which left the traceroute no time. When the time runs out, the output says
  which command it stopped. A target that starts with a dash, which ping would
  have read as an option, or a name with a port, is refused before anything
  runs.

## [0.2.0] — 2026-12-14

The first stable release of the `v0.2` line, built from the `release/v0.2`
branch: the daemon of `v0.2.0-beta3`, and packages and a release that carry
the license texts of everything compiled in. Everything `v0.2` adds since
`v0.1.2` is in the pre-release sections below.

### Fixed
- **The licenses of what is inside the binary now come with it** (#63). The
  packages install `/usr/share/doc/veilbridge/LICENSE` and
  `THIRD_PARTY_NOTICES`, and both files are attached to every release next to
  the binaries. The second one holds the license texts and copyright notices
  of the Go modules compiled into `veilbridged` and of the npm packages in the
  web panel; it is generated from the build and checked against the built
  binaries, so it cannot fall behind them. Until now the binaries and
  packages carried no license text at all.

## [0.2.0-beta3] — 2026-10-10 — pre-release

`v0.2.0-beta2` with one packaging fix, built from the `release/v0.2` branch.
Nothing new; the daemon is the same code as beta2.

### Fixed
- A firmware upgrade that keeps settings now keeps the panel's data too (#62).
  The package adds `/etc/veilbridge` to OpenWrt's backup list, so the admin
  password hash, VPN keys and restore points are no longer dropped by
  `sysupgrade`. Only a package that already has the fix protects the data:
  upgrade before flashing, reinstall after. The backup now contains secrets;
  keep it private.

## [0.2.0-beta2] — 2026-09-29 — pre-release

`v0.2.0-beta1` with one serious fix for its firewall writes, built from the
`release/v0.2` branch. Nothing new; the API of `v0.2.0` stays frozen.

### Fixed
- The router's own firewall check before a port forward, a traffic rule or a
  move of a rule is staged never ran on a router: the panel was not allowed to
  start it, took the failure for "no warnings" and staged every draft (#61).
  It runs now. A draft the firewall would drop is refused with the firewall's
  own words; its notes that drop nothing ("disabling reflection" on OpenWrt
  23.05, an entry staged switched off) are not refusals; a check that cannot
  run stages nothing.
- English counts of zero read "0 address", "0 minute ago"; now "0 addresses",
  "0 minutes ago".

## [0.2.0-beta1] — 2026-09-27 — pre-release

The first build with the whole `v0.2` scope — uplink, local network, firewall,
static routes and a way back in after a change that stuck — still a
**pre-release**: for testing on routers people can reach by cable, never
offered as the latest release. The API of this version is frozen from here;
only fixes until `v0.2.0`.

### Added
- **A way back after a network change that stuck**
  ([#38](https://github.com/veilbridge-os/veilbridge/issues/38)):
  `veilbridged -restore-network` puts the network, firewall and
  address-handout settings back from before the last change that stuck —
  changes the router undid by itself are skipped — and leaves everything else
  alone. `-list-restore-points` shows what each restore point would change,
  `-restore-point <id>` goes further back, and the settings being replaced
  become a restore point themselves, so a restore can be undone. While a change
  still waits for confirmation it refuses and says when the router will undo
  it (`-force` to override). Works with no network: over ssh, on a console,
  in OpenWrt's failsafe mode after `mount_root`. Instructions:
  [`docs/emergency-access.md`](./docs/emergency-access.md). Verified on the
  router over ssh and on the VM from its console and from failsafe mode, each
  time after a confirmed change that had cut the way in.
- Static routes through the API (`GET`/`PUT /network/routes`,
  `DELETE /network/routes/{id}`): add, edit, switch off and remove, staged and
  applied under the confirmation window. Each route says whether the kernel is
  actually using it — the router's own status lists routes the kernel refused.
  Refused before they reach the router: a gateway outside the chosen
  connection's network (the router would accept the route and never use it),
  and a network and metric the router already routes — a connection's own
  network, another route, or a route of the tunnel — because the network
  service would take that route over and remove it together with the new one.
  A route written in the older address-plus-mask form keeps its form when
  edited ([#37](https://github.com/veilbridge-os/veilbridge/issues/37)).
  Verified on both stands: a route that cut the panel off came back by itself
  when nobody confirmed; an unrelated route of somebody else's survived adding,
  editing, switching off and removing ours.
- **The static routes screen** (menu: Network rules → Static routes). Every
  route's state comes first: working, off, not working — with the reason when
  it can be told ("the gateway is outside the network of the connection") —
  or not checked, for a route in its own table. Add a route to a network or to
  a single host; the connection is picked by the gateway. A network the router
  already routes is refused with a one-click "Set metric 10"; a route with
  settings the panel does not show can only be switched on and off or removed;
  IPv6 routes are listed read-only
  ([#48](https://github.com/veilbridge-os/veilbridge/issues/48)). Verified on
  the router through the screen itself: both refusals at their fields, the
  one-click fix, a route confirmed and working in the kernel next to another
  program's route that survived its removal, and a route cutting the panel off
  that came back by itself with the screen saying so.

### Changed
- **The panel no longer says your traffic goes through the tunnel when it
  does not** ([#49](https://github.com/veilbridge-os/veilbridge/issues/49)).
  The routing rules screen says at the top that the rules do not change where
  traffic goes yet, marks every rule "not in effect" with the reason (a subnet
  rule marks traffic that nothing routes, #47; a domain rule is only written
  down), turns adding off and drops the "Check" button, which measured the
  tunnel itself and answered "OK" for any rule. The dashboard calls its
  address the *tunnel exit* — how sites see traffic sent into the tunnel —
  instead of "the address sites see … so traffic really does leave through
  the tunnel", and says next to it that the devices on the network still go
  out directly. Its button is "Check the tunnel" and answers about the
  tunnel only. A node that is not on is no longer called "standby": nothing
  takes over from it until failover exists. Existing rules stay visible and
  can be deleted. Checked in
  demo mode at 360 and 1440 px, light and dark, in English and Russian.
- The local network screen on a phone lists devices as cards, with the pin
  button kept on screen — a table scrolled sideways put it past the edge. A
  device whose lease has run out says "expired" instead of a dash, and an
  empty network reads "no devices yet" instead of "0 devices"
  ([#33](https://github.com/veilbridge-os/veilbridge/issues/33)). Checked in
  every state (loading, no local network, handout off, no devices, 16 devices,
  an expired lease, a refused field, a change being confirmed, device
  unreachable) at 360, 768 and 1440 px, light and dark.

### Fixed
- The dashboard no longer reads "handshake no handshake yet" when the tunnel
  has never shaken hands.
- A refusal at a field no longer lies over the next field or button: two-line
  refusals (the panel's sentence and the device's words) overlapped the next
  label on the local network screen at 360 px. Fixed once for every form.

### Known issues
- Subnet rules "through the tunnel" (since v0.1) mark the traffic, but nothing
  routes the mark, so the traffic does not go through the tunnel
  ([#47](https://github.com/veilbridge-os/veilbridge/issues/47), planned for
  `v0.3`). Domain rules are only recorded and are not enforced until DNS
  interception (`v0.4`). The path check on a rule and the dashboard's egress
  address measure the tunnel itself, so they look right while the traffic of
  the devices on the local network goes out directly. From this release the
  panel says so instead of claiming otherwise (see *Changed*,
  [#49](https://github.com/veilbridge-os/veilbridge/issues/49)).

## [0.2.0-alpha2] — 2026-09-26 — pre-release

The second build of the `v0.2` line, still a **pre-release**: static routes
and emergency access are to come, and it is never offered as the latest
release. The firewall is in; so are fixes for three defects of `alpha1`.

### Added
- `GET /firewall`: zones with their role (internet side, local network —
  derived from what a zone does, not from its name), which zone may reach
  which, forwarded ports and traffic rules, with the rules the firewall
  package ships marked as the system's (read-only in the panel). Reading only;
  changes follow ([#35](https://github.com/veilbridge-os/veilbridge/issues/35)).
- Port forwards through the API: add, edit, switch off and remove, staged and
  applied under the confirmation window like every firewall change. The
  device's own firewall checks the draft before it is accepted — it silently
  skips an entry it cannot use, so its warnings are treated as a refusal.
  Verified on the router: a forwarded port answers from outside, closes by
  itself when nobody confirms, and closes again when removed.
- Your own firewall rules through the API (`PUT /firewall/rules`,
  `DELETE /firewall/rules/{id}`): allow or block traffic to the router or
  through it, by zone, protocol, ports (one, a range, or a list) and IP
  version; add, edit, switch off, remove. The rules the firewall ships stay
  read-only. **Order matters** — the first matching rule wins — so a new rule
  can be placed in front of an existing one, and a rule that could never act
  where it would land (an earlier rule already decides the same traffic the
  other way) is refused with that rule's name instead of being accepted and
  silently doing nothing. A rule with conditions the panel does not show yet
  (source address, schedule, …) names them, and can be switched on and off or
  removed but not edited here
  ([#35](https://github.com/veilbridge-os/veilbridge/issues/35)). Verified on
  the router: a rule blocking the panel from outside, placed in front of the
  rule that allows it, closed the panel and the settings came back by
  themselves when nobody confirmed.
- Move one of your own rules in the list (`POST /firewall/rules/{id}/move`):
  in front of another rule, or to the end. The move is its own row in the
  list of changes — "Place in the list — Game console: No. 11 → No. 10" —
  both right away and after a reload; before, a reorder would have been an
  invisible change. A move that would put the rule where an earlier rule
  always decides first is refused, naming that rule. Firmware rules do not
  move, but your rule can go above them
  ([#46](https://github.com/veilbridge-os/veilbridge/issues/46)). Verified on
  the router: moving a block of the panel in front of the rule that allows it
  closed the panel, and the order came back by itself when nobody confirmed.
- A `dhcp-server` capability: a device with one network port and no Wi-Fi has
  no local network to hand addresses out on, says so with a reason, and the
  panel does not show a local network section there at all
  ([#34](https://github.com/veilbridge-os/veilbridge/issues/34)).

- **The firewall screen** (menu: Network rules → Firewall). What is open
  from the internet, first and in one sentence; port forwards with the device
  picked from the devices on the network; your own rules, numbered as the
  device runs them, switched on and off, moved by dragging or with arrows;
  firmware rules folded, read-only; zones as a reference. A rule that could
  never act where it would land is refused next to "Place in the list", with a
  one-click "Put it before …". Every change goes through the apply bar under
  the confirmation window
  ([#36](https://github.com/veilbridge-os/veilbridge/issues/36)). Verified on
  the router through the screen itself: a forwarded port answered from outside
  and closed again when removed; a rule blocking the panel was put in front of
  the rule allowing it and came back by itself when nobody confirmed.
- Settings search finds sections by the words people use for them: "port
  forwarding", "проброс портов", "NAT" find the firewall, "DHCP" the local
  network, "PPPoE" the internet connection — and says which word matched
  ([#32](https://github.com/veilbridge-os/veilbridge/issues/32)).

### Changed
- The panel uses the words router owners already know: **DNS servers**
  instead of "Resolvers", and **MAC address** instead of "Hardware address",
  in both languages and in the list of staged changes
  ([#26](https://github.com/veilbridge-os/veilbridge/issues/26)).

### Fixed
- A change to one of several entries — a rule, a port forward, a reserved
  address — now says **which** entry it is about. Switching off the rule that
  keeps the panel reachable was listed as just "Rule is on: yes → no", next to
  other changes, with nothing to say which rule.
- A port forward being removed was listed, after reloading the page, with the
  word `redirect` instead of the forward itself ("tcp 8443 → 192.168.1.50:443"),
  exactly when the operator was about to confirm it. Present in
  `v0.2.0-alpha1`.
- The address kept for a device can be changed again: pinning a device the
  panel had already pinned to another address was refused with "not a valid
  section name", because the panel creates entries without a name and then
  refused to address them by position. Present in `v0.2.0-alpha1`.
- A warning about losing access now says how to get back: on the local
  network screen — reconnect, open the new address (shown) and confirm in
  time; on the internet screen — a cable into a local network port and the
  panel's address there, which does not depend on the uplink
  ([#31](https://github.com/veilbridge-os/veilbridge/issues/31)).
- Lease time in the list of changes reads "12 hours → 2 hours" instead of the
  device's spelling "12h → 2h"; a lease set in days or weeks (`1d`, `1w`, as
  LuCI allows) is no longer read as zero
  ([#30](https://github.com/veilbridge-os/veilbridge/issues/30)).
- The warning read before applying ("settings come back by themselves in N
  seconds") now quotes the device's actual confirmation window instead of a
  number written into the interface, and the countdown bar measures from the
  real window even when the page is opened halfway through it
  ([#29](https://github.com/veilbridge-os/veilbridge/issues/29)).
- When the device refuses a value, the refusal now always lands next to the
  field it is about, on the internet and local network screens and in the
  pin dialog. The device names the field (`errors[].location` in the API)
  instead of the panel guessing it from the wording
  ([#28](https://github.com/veilbridge-os/veilbridge/issues/28)); on the local
  network screen the message is also in the interface language now, followed
  by the device's own words.
- A change to the **local network** address was listed for confirmation as
  "Connection type / Address on the internet side / Network mask" — the words
  of the uplink. The device now sends a stable key with every row
  (`labelKey`), the panel translates exactly that key, and the build fails if
  any key the device can send has no translation
  ([#27](https://github.com/veilbridge-os/veilbridge/issues/27)).
- On a 360 px phone the list of staged changes no longer runs 3 px off the
  screen in Russian, and the "pin an address by hand" dialog is no longer cut
  off at the right edge.

### Known issues
- Static routes, emergency access, Wi-Fi and clients are not managed yet.
- The panel speaks plain HTTP.
- Firewall rules with conditions the panel does not show (source address,
  schedule, rate limit) can be switched on and off or removed, not edited.
- Switching an existing rule back on is not checked against the rules above
  it; a rule an earlier one already decides stays inert.

## [0.2.0-alpha1] — 2026-09-25 — pre-release

The first public build of the `v0.2` line. It is a **pre-release**: the version
is not complete (firewall, static routes and emergency access are still to
come), and it is never offered as the latest release.

### Added
- Safe apply: network changes are staged, shown as a before/after diff in the
  panel's own words, and applied through a transaction that restores the
  previous settings by itself if the operator's browser does not confirm in
  time — also when the daemon dies inside the confirmation window.
- Internet (uplink) screen: DHCP, static address or PPPoE, DNS servers.
- Local network screen: router address, address handout and lease time, the
  clients holding an address, and reserving an address for a device from the
  client table.
- Capabilities: the panel hides what the hardware cannot do and says why.
- Live updates over one event stream; device vitals (model, firmware, load,
  memory, writable space) with a short history kept in RAM only.
- The tunnel engine is chosen by probing the kernel: kernel TUN where
  available, a userspace fallback otherwise; the choice is shown in the API.
- Rebuilt panel: new shell and dashboard, dark theme, layouts from 360 px.
- `install.sh`: `VB_VERSION` installs a specific release,
  `VB_ALLOW_DOWNGRADE=1` goes back on purpose (without it the installer never
  moves a router to an older version, on opkg or apk), and the result is
  verified against the release checksum instead of trusting the package
  manager.

### Changed
- The panel no longer polls; the dashboard reads the event stream.
- The daemon refuses to start outside OpenWrt; `-demo` runs the panel anywhere.

### Known issues
- Firewall, port forwarding, static routes, Wi-Fi and clients are not managed
  yet — keep LuCI for those.
- The panel speaks plain HTTP.
- Some labels still use code words ("Resolvers") —
  [#26](https://github.com/veilbridge-os/veilbridge/issues/26).
- The binary is ~2.4 MB larger than v0.1 because the userspace engine is now
  reachable as a fallback on every device.

## [0.1.2] — 2026-09-25

A packaging fix on the `v0.1` line. The daemon and the panel are unchanged.

### Fixed
- **OpenWrt 25.12 and later can install VeilBridge.** v0.1.1 shipped only
  `.ipk`, and 25.12 replaced opkg with apk, so the one-line installer failed with
  "download failed". Every release now ships `.apk` next to `.ipk`, and
  `install.sh` picks the one the router can use.
- A package for the wrong CPU no longer kills a working installation. Under
  opkg it is refused before anything is unpacked; under apk, which cannot refuse,
  the working binary is saved and put back.

## [0.1.1] — 2026-09-19

### Added
- OpenWrt package (`.ipk`) with a procd service that starts on boot, an
  owner-only `/etc/veilbridge`, and a one-command installer that verifies the
  checksum.

### Changed
- The shared manager wiring now lives in the OpenWrt adapter, the only
  supported platform.

## [0.1.0] — 2026-09-19

First public release.

### Added
- Import AmneziaWG configuration files, obfuscation parameters included.
- Exit node list with live handshake status; switch the active exit in one click.
- Dashboard: WAN address, tunnel egress address, tunnel status, CPU, memory, uptime.
- Routing rules: which domains and subnets go through the tunnel or direct (nftables).
- Path checks that compare egress addresses instead of trusting `200 OK`.
- 13 interface languages (English and Russian complete).
- `-demo` mode, `-version`, static binaries for amd64 and arm64 with the UI embedded.

[Unreleased]: https://github.com/veilbridge-os/veilbridge/compare/v0.2.0-beta1...HEAD
[0.2.0]: https://github.com/veilbridge-os/veilbridge/compare/v0.2.0-beta3...v0.2.0
[0.2.0-beta3]: https://github.com/veilbridge-os/veilbridge/compare/v0.2.0-beta2...v0.2.0-beta3
[0.2.0-beta2]: https://github.com/veilbridge-os/veilbridge/compare/v0.2.0-beta1...v0.2.0-beta2
[0.2.0-beta1]: https://github.com/veilbridge-os/veilbridge/compare/v0.2.0-alpha2...v0.2.0-beta1
[0.2.0-alpha2]: https://github.com/veilbridge-os/veilbridge/compare/v0.2.0-alpha1...v0.2.0-alpha2
[0.2.0-alpha1]: https://github.com/veilbridge-os/veilbridge/compare/v0.1.2...v0.2.0-alpha1
[0.1.2]: https://github.com/veilbridge-os/veilbridge/compare/v0.1.1...v0.1.2
[0.1.1]: https://github.com/veilbridge-os/veilbridge/compare/v0.1.0...v0.1.1
[0.1.0]: https://github.com/veilbridge-os/veilbridge/releases/tag/v0.1.0
