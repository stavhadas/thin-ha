# 0017 — Remote access: what S-7 showed, and what it changes in 0015

| | |
|---|---|
| Status | Accepted |
| Date | 2026-12-25 |
| Changes | [0015](0015-remote-access-tailscale-funnel.md) (points 3, 4, 6 and 9, and its S-7 conditions); [requirements.md](../requirements.md) G-01, G-03; [arch.md §3.1, §3.4, §4, §10](../arch.md#10-security-architecture-g-19-nfr-06); [contracts.md §7](../contracts.md#7-traceability-v1-must-frs-with-an-api-surface); [dependencies.md](../dependencies.md) |
| Related | FR-67 · FR-73 · G-01 · G-03 · G-13 · G-19 · [S-7](../spikes/S-7.md) |

## Context
[S-7](../spikes/S-7.md) passed: a phone used a page through Tailscale Funnel for more than 10 minutes without a VPN app, and TLS ends on the Pi. It also answered the questions that 0015 left open, and found one problem.

**The problem:** in userspace mode, tailscaled passes a connection from a tailnet device to **any** port of the Pi on to `127.0.0.1`. S-7 reached ports 80 and 22 this way. Such a request would arrive on the LAN listener and get around the remote policy. Tailscale's own block (`--shields-up`) could not be turned on while Funnel is on. The public link is not affected: Funnel publishes port 443 only.

## Decision
1. **While remote access is on, the LAN listeners answer loopback clients only on `/health`.** Everything else gets `403`. A connection that tailscaled passes on always comes from loopback, and a real LAN client never does. This is still decided by where the connection comes from, never by a header. Scripts on the Pi itself use the hub's LAN address meanwhile.
   - SSH (port 22) is outside the core. A device in the user's own tailnet can reach it and still needs the Pi's login. The remote-access page in the docs says so.
   - The MQTT broker needs its random password, as before.
   - Port 8443 itself can be reached the same way. That gives such a device nothing extra: it gets the remote policy, and can only forge the client address that the login limit and the login list use. The limits per account and in total still apply.

2. **Memory and installed size don't decide whether remote access ships** (the owner's decision). S-7 measured 42–46 MB for tailscaled. While remote access is on, G-01 is ≤ 250 MB; G-03 stays ≤ 300 MB, with about 72 MB for the two Tailscale programs. Both are still measured. With remote access off, G-01 doesn't change.

3. **The client address is trusted for the login limit.** tailscaled replaces a forged `X-Forwarded-For` and removes forged `Tailscale-User-*` headers. FR-65's per-address limit therefore also applies to remote logins, with its own counters.

4. **Login limits for remote requests**, besides the per-address one: per account, 10 failures in 5 minutes, then 15 minutes locked; for all remote logins together, 30 failures in 5 minutes, then 5 minutes closed. They are checked before the password is hashed, so an attack can't slow down LAN logins. They never affect LAN logins or sessions that already exist. An attacker who knows a username can keep that account from logging in anew remotely; that is accepted.

5. **A session works only on the side where it was created.** A cookie copied from the LAN is useless on the public address, and the other way round.

6. **The mode is changed only through `updateRemote`**, not through the settings document, so the check that onboarding is done can't be skipped. `Settings.remote` holds only `allow_admin`. When that is off, remote API tokens of admins also act with the user role.

7. **The hub's name in the tailnet is `home`.** The address appears in public certificate logs, so it shouldn't say which software answers.

8. **The sign-in expires after 180 days by default.** The hub warns 14 days before, and the setup screen says how to turn the expiry off in Tailscale's admin console.

9. **Tailscale counts as a runtime dependency** (10 of 15, G-13), like Node.js and Zigbee2MQTT; 0015 said it didn't. The binaries are pinned in `packaging/versions.env`.

10. **The web app draws the QR code**, with a small encoder of its own. Nothing else needs one, so `internal/remote` doesn't have it.

## Alternatives considered
| Option | Why not |
|---|---|
| `--shields-up` | Can't be combined with Funnel, and it blocks the private mode, which needs incoming connections. |
| Tailscale access rules (ACLs) for the ports | They live in the user's Tailscale account. The hub can't set or check them. |
| Apply the remote policy to loopback clients on the LAN listeners instead of refusing them | Two ways in for the same clients, and a cookie for each. Nobody needs the second one. |
