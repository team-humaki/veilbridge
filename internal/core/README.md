# internal/core

Abstract manager interfaces: VPNManager, RoutingManager, SystemManager and
NetworkManager (reads) and DeviceManager (the devices on the local network,
M4). Adapters implement these per platform. The API layer depends
only on these interfaces, never on a concrete adapter. See the architecture
notes in CONTRIBUTING.md

Two interfaces are deliberately kept apart from the managers above:

- `NetworkWriter` — changing network configuration. Separate from
  `NetworkManager` because reading is safe and writing is not: a getter cannot
  lock anybody out. Its methods only *stage*; the apply transaction commits.
- `VitalsReader` — the cheap local read for anything on a timer. `SystemInfo`
  is not that: filling it asks a third party for the device's public address,
  which is fine per request from a human and is an outbound stream when polled.

Layout:
- `types.go` — domain model (Node, RouteRule, SystemInfo, Vitals, WANConfig,
  NetworkInterface, WANStatus, ConfigChange, PathProbe, …).
- `managers.go` — manager interfaces, the `Adapter` bundle, the optional
  `LANReader`, `ErrNotImplemented`, `ErrNoWAN` and `ErrNoLAN` (a device with no
  uplink or no local network is a state, not a failure).
- `LANReader` / `LANWriter` are optional: the API asks for them by type
  assertion and answers 501 when the adapter lacks them, which is not the same
  as "this device has no local network" (404).
- `firewall.go` — the firewall in the panel's words: zones and their role,
  forwardings, port forwards, rules (with the conditions the panel does not
  show yet named in `unsupported`); `FirewallReader`/`FirewallWriter` are
  optional capabilities of an adapter, like `LANReader`.
- `devices.go` — a device on the local network (keyed by its hardware
  address), `MergeDevices` (what the router observes plus what the owner said:
  a name, "known"), and the private-address test. `DeviceObserver` is optional:
  an adapter that has it is asked to look on a timer, so "last seen" does not
  depend on somebody watching. `DeviceInternetWriter` is optional as well: it
  stages turning a device's internet off and on (#53), and the list says
  `internetControl` only where the adapter has it. `MarkHere` marks the device
  a request came from, by its address, and marks nothing when it cannot tell.
- `schedule.go` — an internet schedule (#54): days a window starts on, from —
  to, checked and spelt one way (`CleanSchedule`), whether it holds at a moment
  of the week and when that next changes, read against the router's clock
  (`ApplySchedule`; a block wins). `DeviceWaker` (#55) is optional too, and
  the list says `wakeControl` only where the adapter has it. Per-device
  `rxBytes`/`txBytes` come with `traffic` (how long counted, since boot or not,
  offloading hiding part of it) — #56.
- `wifi.go` — the optional `WiFiProvider` / `WiFiManager` (#57): radios,
  networks, allowed channels and how the caller is connected. Passwords are
  requested separately, never returned by the polling status call. Radio and
  country edits are staged for the confirmation window; name/password/security
  edits are staged by the adapter and applied at once by the API through
  `ApplyCoordinator.ApplyNow`, only with an empty draft. The guest network
  (#58) is the optional `WiFiGuestManager`: making, turning off and removing it
  are staged for the confirmation window; `WiFiGuest` in the status says its
  state, whether it is on the air now, and why guests could not be kept from
  the home network when that is so (`blocked`).
- `rules.go` — a routing rule's state on the device (#47): `EvaluateRules`
  takes the set in place, the connection's facts and a `PathLookup` (the
  device's own routing decision for one address) and says what each rule
  does, from the answers for a few addresses of its network; `MatchRule` is
  which rule decides an address. `RouteProbe` is the answer to "where does
  this address go".
- `refusal.go` — `FieldError` / `Refuse`: a refusal that names the request
  field it is about, returned by the API as `errors[].location`.
- `capabilities.go` — what a device can do, and why not when it cannot. The
  `reason` is written in the panel's own words; device nodes, package names and
  errno values live in `detail`.
- `apply.go` — the transaction: snapshot → stage → commit → confirm, with an
  automatic revert when nobody confirms in time. `ApplyNow` uses the same
  coordinator to serialize an immediate edit with other applies, but has no
  confirmation window (Wi-Fi access edits, not radio edits). `Stage` runs a
  multi-step staging under the same lock (no apply lands half-way through it),
  and `Exclusive` serializes dropping the draft with it.
- `mock/` — in-memory implementations so the API layer can be tested without a
  real OS or VPN engine (with compile-time interface assertions). It is also
  what `-demo` serves, which is why its data is kept plausible and inside the
  documentation address ranges.

Depends on the standard library only.
