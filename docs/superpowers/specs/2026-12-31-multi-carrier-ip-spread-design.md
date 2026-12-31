# Multi-Carrier Fault-Domain IP Spread & Reverse Bond Polish

**Date:** 2026-12-31
**Target Release:** `v5.0.2-custom.22`
**Scope:** Small-to-medium feature across `wat/`, `cmd/wattun/`, `cmd/wattun/mgr/`, `cmd/wattun/panel/`, and `cmd/wattun/panel/web/`.

## Intent & Why
Operators running a commercial VPN service on multi-IP Entry servers (typically **1 IPv6 + 1–2 IPv4**) with multi-carrier bonded tunnels (e.g. `grpc + tls + h2` in `Adaptive` mode) want **zero-felt-downtime redundancy**:
- If an IP or IP range (e.g. IPv6) gets filtered or rate-limited, users should not feel a 3–8s freeze.
- If a protocol/carrier (e.g. `gRPC`) gets DPI-throttled, another carrier on another IP should already be warm and take over seamlessly.
- Operators should see at a glance in `Carriers together` which IP each carrier is actively using, and be able to add extra carriers (`Add a leg`) directly on full-reverse tunnels too.

## Goals, Non-Goals & Anti-Goals
- **Goals:**
  1. Fix full-reverse multi-carrier sync (`SyncReverseSrcPool`) so every leg in a full-reverse bond (`peer-grpc`, `peer-tls`, `peer-h2`, etc.) is synced to Exit, not just single-carrier `peer` and `-rev` legs.
  2. Implement **Rotated Primary IP per Carrier (Fault-Domain Spread)** as the default for multi-carrier tunnels with 2+ `src-pool` IPs (with an opt-out toggle `src-pool-spread: false` → "Same primary IP for all carriers").
  3. Surface the **live active local IP** (`v6` / `v4` badge + IP) on each leg in `Carriers together` (for both direct and reverse tunnels).
  4. Support `Add a leg` directly on full-reverse tunnels (`reverse: true`) with automatic rotated `src-pool` sync to Exit and rollback on failure.
- **Non-Goals:**
  - No wire protocol changes; 100% backward-compatible with older Exit binaries (retries `tunnel.edit` without `peer-mode` if refused).
  - No new external Go or JS dependencies; strict `style-src 'self'` CSP and zero brand strings before login (`TestNoFingerprintBeforeLogin`).
- **Anti-Goals:**
  - Do NOT multiply `Carriers × IPs` into 9+ separate `BondIO` legs on reverse bonds (avoids RAM/FD/DPI bloat).
  - Do NOT silently drop backup IPs from any carrier: every carrier still retains the full IP list as automatic failover backups.

## Approaches Considered
1. **Approach 1 — Rotated Primary IP per Carrier (Picked):**
   Each carrier leg `i` receives the tunnel's `src-pool` rotated by `i % len(ips)` (`grpc`: `[v6, v4-1, v4-2]`, `tls`: `[v4-1, v4-2, v6]`, `h2`: `[v4-2, v6, v4-1]`). With `Adaptive`, traffic rides `#1 Active` (`grpc` on `v6`) while `tls` (`v4-1`) and `h2` (`v4-2`) stay warm on distinct IPs. If `v6` stalls, failover to `tls` on `v4-1` is sub-second. Works cleanly even with just 2–3 IPs, no path explosion. Includes a Settings toggle to revert to shared primary IP if desired.
2. **Approach 2 — Same Primary IP for All Carriers (Rejected as default):**
   All legs share `[v6, v4-1, v4-2]`. Rejected as default because an IPv6 blackhole/throttle stalls all 3 carriers simultaneously, causing a 3–8s user-visible freeze. Kept available via the `src-pool-spread: false` toggle.
3. **Approach 3 — Full `Carriers × IPs` Bond Matrix (Rejected):**
   Creates 6–9 separate `BondIO` legs, tripling socket/RAM/DPI footprint and cluttering the UI.

## Design Summary

### 1. Config & Scepter Sync (`cmd/wattun/mgr/ip_roles.go`, `panel/ip_roles.go`, `panel/actions.go`)
- Add optional boolean YAML key `src-pool-spread` (default `true` when omitted; `"false"` disables rotation so all carriers share the unrotated `src-pool` order).
- Add helper `rotateIPs(ips []string, offset int) []string`.
- In `SyncReverseSrcPool(name)`:
  - When `IsReverse(name)` and `len(legs) > 1`: for each leg `i, leg := range legs`, target key is `"peer-" + leg` and local listen key is `"listen-" + leg` (fallback `"listen"`).
  - When `IsReverse(name)` and `len(legs) == 1`: target key is `"peer"`, local listen key is `"listen"`.
  - For mixed tunnels (`!IsReverse(name)`): every `-rev` leg `i` gets `"peer-" + leg` / `"listen-" + leg`.
  - When `len(ips) >= 2` and spread is enabled (`Cfg(name, "src-pool-spread") != "false"`), rotate `ips` by `i % len(ips)` per leg so each reverse leg has a distinct `#1 Primary` IP and all other IPs as backups.
  - Send `peer-mode` (default `active-backup`) with existing legacy-Exit fallback retry.
- In `bondAddReverse` / new `bondAddCarrier` (`cmd/wattun/mgr/bond.go`):
  - Allow adding a new reverse carrier (`tcp`, `tls`, `ws`, `wss`, `h2`, `h2c`, `grpc`) onto a **full-reverse** tunnel (`reverse: true`) as well as direct tunnels: open a free port on `listen-<c>`, write `peer-<c>` using `rotateIPs(ips, newLegIndex)` + `peer-mode` on Exit, append `+<c>` (for full-reverse) or `+<c>-rev` (for direct), wait for alive, and roll back cleanly on failure.

### 2. Live Active Local IP Visibility (`wat/carrier_tcp.go`, `wat/bond.go`, `cmd/wattun/main.go`)
- Track the active local IP address on `TCPPoolServer` / `ReverseListenIO` (from accepted connections' `conn.LocalAddr()`, updated atomically on accept/read, cleared when no active slots remain) via an optional interface `interface{ ActiveLocalIP() string }`.
- In `BondIO.Stats()` / `/stats` (`cmd/wattun/main.go`), populate `src_ip` on each path stat from `ActiveLocalIP()` when the path label does not already encode `@<ip>` (so reverse legs report their real live IPv4/IPv6!).
- For single-carrier full-reverse tunnels (`len(paths) == 1`), expose the active local IP in `/stats` / `/paths` as well.

### 3. Web Panel UI (`cmd/wattun/panel/web/tunnels.js`, `srcpool.js`)
- In `Carriers together` (`renderMulti` in `tunnels.js`): show a compact `v6`/`v4` tag + active IP next to each carrier leg whenever `p.src_ip` is reported (and show the synced IP pool summary on single-carrier reverse Carrier cards).
- Enable the `+ Add a leg` button on full-reverse paired tunnels (`t.reverse && t.paired && !SHAPES.test(c)`) as well as direct tunnels.
- In `Settings → Outbound IP pool` (`srcpool.js`): when a tunnel has 2+ carriers (`isBonded`), show a clean checkbox/toggle **"Spread primary IP across carriers (Recommended)"** (default ON, saves `src-pool-spread: ""` when ON or `"false"` when OFF).

## Verification Plan
- Unit tests for `rotateIPs`, multi-carrier full-reverse `SyncReverseSrcPool` (spread ON vs OFF, 2 IPs vs 3 IPs, revert to Single IP, legacy Exit fallback), `bondAddReverse` on full-reverse tunnels, `TCPPoolServer.ActiveLocalIP()`, and JS syntax/exports/no-fingerprint tests.
- Full verification: `GOOS=linux GOARCH=amd64 go vet ./...`, `go test -race -short ./cmd/wattun/... ./internal/...`, targeted `go test -race -short ./wat/...`, `node --check cmd/wattun/panel/web/*.js`, and static `linux/amd64` + `linux/arm64` builds.
