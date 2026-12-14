# internal/awgnetstack

Thin vendored fork of `amneziawg-go/tun/netstack` (v1.0.4, MIT) with two
one-line gVisor-compat patches: `pkt.IsNil()` → `pkt == nil` (in `WriteNotify`),
and the local address added as `netip.PrefixFrom(ip, ip.BitLen())` (in
`CreateNetTUN`; newer gVisor uses the `netip` address types).

**Why (verified in Phase 3):** amneziawg-go's own gVisor pin (~2025-06) breaks
`go build` (a `bridge_test`/`stack_test` package-name inconsistency in
`pkg/tcpip/stack`); the newer gVisor `go` branch fixes that but removed
`PacketBuffer.IsNil()`. We force the newer gVisor and apply the fixes here.
The upstream MIT header is preserved; only those two lines differ, besides the
package clause and the package comment above it. `tun_test.go` covers the second one.

Re-derive on any amneziawg-go bump: diff `tun.go` against the upstream
`tun/netstack/tun.go` — only those two lines should differ. Drop this fork once
amneziawg-go itself builds against the gVisor pinned in `go.mod`. See
`docs/embedding-notes.md` and the architecture notes in CONTRIBUTING.md
