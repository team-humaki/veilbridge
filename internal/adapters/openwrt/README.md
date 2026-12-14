# internal/adapters/openwrt

The OpenWrt implementation of the core managers, and the only adapter: the
daemon refuses to start on a host without `/etc/openwrt_release` (see
`../detect.go`).

It reads the device over `ubus` (see `ubus/`) and `/proc`/`/sys`, stages
configuration changes with `uci`, commits them only through the apply
transaction, and renders routing with nftables. VeilBridge ships its own
routing and does NOT depend on podkop.

Files:

- `adapter.go` — package doc + the product constructor, which picks the
  tunnel engine by probing the kernel (kernel TUN, or the userspace fallback)
- `wiring.go` — the adapter struct and the engine-injecting constructor
- `vpn.go`, `routing.go`, `system.go` — one manager each
- `tunnel_route.go` - the active connection in the kernel's routing (#47):
  its own table instead of main, rules ahead of main (the engine's own
  socket bypasses the tunnel; traffic a rule marks takes the table, or is
  refused when the connection is down, and always with the userspace
  engine, which has no interface to take it; everything else takes the router's
  own networks first, then the connection's networks), all with `ip`, which
  BusyBox provides. The firewall side is shipped by the package into fw4's
  include directory (`packaging/openwrt/usr/share/nftables.d`), into the
  chains of the zone named `lan`, OpenWrt's default: with the local network
  in a zone under another name, routing rules are refused with that reason.
  `Restore` puts all of it and the active node back after a restart
- `route_probe.go` / `route_lookup_linux.go` - the rules screen's answers
  (#47): where traffic of a device on the local network to an address goes,
  asked of the kernel over netlink (`RTM_GETROUTE` with the mark the rules in
  place would give it, since BusyBox `ip route get` takes no mark) as a packet
  arriving on the marked interface from an address of its network, so other
  policies by incoming interface or source count (in a family the local
  network has no address in, as the router's own packet); and a TCP
  connection to it with that mark, from the router itself. The set applied is
  kept in `/tmp`, which a reboot clears together with the marking table, so a
  restarted panel still knows what marks the traffic. The rules' states are
  this answer for a few addresses of each rule's network. Not asked: marks of
  other packages (mwan3, pbr) and the firewall
- `network.go` — reading L3 interfaces and identifying the uplink
- `network_write.go` — staging uplink edits, the words the panel uses for a
  configuration key, and reading a draft back off the device
- `lan.go` / `lan_write.go` — the local network: its address, the address
  handout and the clients holding an address (M3.2)
- `firewall.go` / `firewall_write.go` / `firewall_rules.go` — the firewall
  (M3.3): zones by what they do rather than their names, forwarded ports,
  rules marked as the firewall package ships them and named by the conditions
  the panel does not show; staging port forwards and the owner's rules, with
  `fw4 check` as the last word, since it exits 0 on an entry it will skip:
  a new `[!]` line after which fw4 drops the section refuses the draft, its
  notes that drop nothing ("disabling reflection" on 23.05) do not, and a check
  that cannot run stages nothing (#61). A
  new rule can be placed in front of another and an existing one moved
  (`uci reorder` takes the final place in the WHOLE file: moving down it is
  one less than the target's place), and a rule an earlier one would always
  pre-empt is refused. A move is read back from `uci changes` (`cfg…='N'`)
  as the rule's number in the list, before and after. Fixtures of both OpenWrt branches are in `testdata/`
- `routes.go` / `routes_write.go` — static routes (M3.4, #37): `route`
  sections read from uci, and whether each is active read from the kernel
  (`/proc/net/route`, in the CPU's byte order) — never from netifd's status,
  which lists routes the kernel refused. Staging refuses a gateway off the
  connection's network and a network and metric the kernel already routes
  (netifd would take that route over and remove it with this one)
- `restore.go` — the emergency command (M3.5, #38): `veilbridged
  -restore-network` puts `network`, `firewall` and `dhcp` back from the newest
  snapshot that differs from them, with no panel and no network needed
- `devices.go` / `neigh_linux.go` — the devices on the local network (M4,
  #51): leases for names, the neighbour table (read over netlink, not by
  running `ip`) for addresses, the access points on the bus for who is on the
  Wi-Fi now, and the bridge's forwarding table (`brforward`: port and age of
  the last frame, in the CPU's byte order) for cable and "last heard". The
  neighbour table is not a sign of presence: it keeps no useful age and a
  sleeping phone is FAILED there
- `devices_internet.go` — turning a device's internet off (M4, #53): one
  named firewall rule per device (`vb_noinet_<mac>`: from the local zone, from
  that address, to any zone, rejected — IPv4 and IPv6), found again by its
  name; a refusal by the firewall takes back only that section
- `devices_schedule.go` — an internet schedule per device (M4, #54): the same
  rule with `weekdays`/`start_time`/`stop_time`, as two sections for a window
  across midnight (`vb_sched_<mac>` in the evening, `…_m` the next morning),
  because the firewall checks the day when a packet passes; read back into one
  schedule and one row in the apply bar. The router's clock comes from `system
  info` (its own local time) and `/var/state/dnsmasqsec` (checked since boot)
- `devices_wake.go` — waking a device (M4, #55): the standard wake packet as
  a UDP broadcast to port 9, pinned to the local network's device with
  `SO_BINDTODEVICE` (no program started); a device last heard on Wi-Fi is
  refused
- `devices_traffic.go` — traffic per device (M4, #56, D-99): a table of the
  panel's own, `inet veilbridge_traffic`, loaded with `nft -f` (not fw4's, so
  a firewall reload keeps it), counting on the forward hook after the filter:
  sent by the sender's hardware address, received by the destination address,
  handed to a device through the addresses it was known by. When counting
  started (uptime) and the device it names live in the table's comment; a
  missing or stale table is made again
- `wifi.go` — Wi-Fi (M4, #57): radios and networks from `uci show wireless`,
  what each radio is doing from `network.wireless status` and `hostapd.<if>
  get_status`, widths and allowed channels from `iwinfo info`/`freqlist` by
  phy name. freqlist marks no-IR channels but not radar ones, so radar is known
  by frequency, and without a country radar channels are not offered (D-102).
  The same name, password and security on several radios is one network. A
  radio edit is staged like any other; a network's name and password are
  staged here and applied at once by the API (D-100). `wireless` is in the
  draft but not in the emergency restore: a password put back that way would
  strand every device that took the new one
- `wifi_guest.go` - the guest network (#58): one bridge for every radio,
  access points isolated by `isolate` and `bridge_isolate`, a firewall zone
  that lets guests to the internet only (DHCP, DNS and neighbour discovery to
  the router; private addresses upstream refused), all under the panel's own
  section names. It recognises a guest network made by hand and leaves it
  alone, checks a live configuration for anything that would let guests
  through (rules or forwardings from every zone, a shared uplink zone, zones
  bound by device or subnet, changed protections) and folds the dozen sections
  into one row of the apply bar
- `uci.go` — the apply transaction (snapshot, commit, revert) and the
  allow-list of programs this package may execute
- `journal.go` — the on-disk apply journal, so a revert survives the daemon
  dying inside the confirmation window
- `capabilities.go` — what this device can do, probed from the kernel and
  hardware rather than from the distribution
- `ubus/` — the typed ubus client (the one seam to `/bin/ubus`), with fixtures
  captured from both supported OpenWrt branches
- `bind_linux.go` / `bind_other.go` — `SO_BINDTODEVICE`, with a no-op off Linux
  so the package still builds on a macOS dev machine

Two rules hold across every file here, and both were paid for on real
hardware:

1. **Staging and committing are different verbs.** Everything in `*_write.go`
   writes to the uci staging area only; the transaction in `uci.go` is the one
   thing that commits. Network, firewall and Wi-Fi radio/country edits use a
   watchdog that restores a snapshot when nobody confirms the panel survived.
   **Wi-Fi access edits are the deliberate exception (#57):** name, password
   and security are staged by the adapter, then committed at once through the
   API's `ApplyCoordinator.ApplyNow`, without a confirmation window and only
   when no other draft or apply is pending. Reverting a password does not
   automatically bring phones back; the dialog shows the new password/QR
   before disconnecting them.
2. **The panel's words live in one table.** `optionLabels` in
   `network_write.go` is keyed by configuration, section ROLE and option, and
   is read both when an edit is staged and when a draft is read back off the
   device. The role matters: `ipaddr` on the uplink is the address a provider
   handed us, and the same key on the local network is this router's own
   address. `describe` returns the English words together with their stable
   key (`labelKey` in the API), and the panel translates only that key. Adding
   a phrase means regenerating `web/src/i18n/diffLabelKeys.ts`
   (`VB_UPDATE_GOLDEN=1 go test ./internal/adapters/openwrt/ -run
   TestDiffLabelKeysFileIsCurrent`) and giving it words in every locale — the
   panel does not build until it has them.
