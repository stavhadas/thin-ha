# 0015 — Remote access built in, through Tailscale Funnel, with a tailnet-only fallback

| | |
|---|---|
| Status | Accepted; spike [S-7](../spikes/S-7.md) passed. Points 3, 4, 6 and 9 are refined by [0017](0017-remote-access-details.md) |
| Date | 2026-12-16 |
| Changes | [requirements.md](../requirements.md#311-remote-access--ecosystems) §3.8, §3.11, new FR-67 and FR-73, NFR-11, NFR-12, **AC-01** (tailscaled as a second, optional helper); [arch.md](../arch.md#2-system-context) §1–§4, §6.1, §8.5, §10–§13, §15; [contracts.md §7](../contracts.md#7-traceability-v1-must-frs-with-an-api-surface); [roadmap.md](../roadmap.md) (milestone MR; M5–M7 releases move up one minor); [ux.md](../ux.md#3-screen-inventory) U-7, §3; [package.md §3, §9](../package.md#3-archive-layout) |
| Related | principle 3 (local first) · principle 7 · G-01 · G-03 · G-07 · G-18 · G-19 · NFR-06 · NFR-11 · [0007](0007-future-device-support.md) · [0014](0014-sensibo-cloud-adapter.md) |

## Context
Until now, remote access was out of the core's scope: requirements §3.11 told users to set up Tailscale or WireGuard themselves, arch §2 allowed no inbound connections, and NFR-12 asked only for a docs page.

The owner wants household members who are away from the home Wi-Fi to control the hub from their phone. The main way **must not need a VPN app on the phone**. A VPN is acceptable as the fallback.

Constraints:
- The project is one part-time developer and runs no servers. Nabu Casa-style cloud services stay "Never" (§3.11).
- Many home connections are behind CGNAT, so an inbound port can't be counted on. Asking users to change their router hurts G-16.
- A browser has to reach the hub over HTTPS with a certificate it trusts, or installing the PWA and the login cookies get in the way.

## Decision
1. **Remote access is a v1 feature (FR-73), in a new milestone MR (`0.7.0`) after M4.** It is off by default.

2. **Transport: Tailscale Funnel.**
   - The core runs `tailscaled` as an optional child process, the same way it runs Z2M. It runs as user `thinha` in userspace-networking mode, so it needs no root, no TUN device and no new capabilities.
   - tailscaled connects out to Tailscale. Funnel publishes `https://<hub>.<tailnet>.ts.net` with a Let's Encrypt certificate, and **TLS ends on the Pi**: Tailscale's relays pass the encrypted stream through.
   - It works behind CGNAT, with no router change and no domain. The user needs a free Tailscale account.
   - tailscaled runs only while remote access is on. Its log upload is turned off (`--no-logs-no-support`). Its logs go to a RAM buffer and its state lives in `/var/lib/thin-ha/tailscale/`.

3. **Three modes**, in `settings.remote.mode`:
   - `off`: the default; no process and no traffic.
   - `public`: Funnel. This is the main way, with no VPN on the phone.
   - `tailnet`: only devices signed in to the user's tailnet can reach the hub. This is the VPN fallback: install the Tailscale app on the phone.

4. **A separate listener for remote traffic** (FR-67).
   - tailscaled proxies to a second core listener on `127.0.0.1:8443`. It is plain HTTP on loopback, and nothing else is told about it.
   - The core treats a request as remote **because of the listener it arrived on**, never because of a header.
   - That listener uses the same router plus a remote policy, which is enforced in `service`/`auth` so REST and WS can't differ:
     - **Host:** only the configured `*.ts.net` name; the CSRF origin list gains that origin.
     - **Onboarding:** never served remotely. Remote access can't be turned on before onboarding is done.
     - **Login limits:** a per-account lockout and a global remote limit, on top of FR-65. FR-65's per-IP limit uses the client IP that tailscaled forwards only if S-7 shows it can be trusted. Remote lockouts don't lock out LAN logins.
     - **Sessions:** each session has an `origin` (`lan` or `remote`), shown in the session list. Remote sessions expire after 7 days idle.
     - **API tokens:** LAN-only unless an admin marks a token "remote allowed".
     - **New remote login:** each one puts a system notification in the inbox.
     - **Admin changes:** a setting "allow admin changes remotely", on by default. When it is off, remote admin sessions act with the user role.

5. **TOTP stays optional** (FR-66 stays a v1.x SHOULD). The docs and the setup screen recommend it once remote access is on.

6. **New package `internal/remote`.**
   - It starts and stops tailscaled with the supervisor's restart and backoff logic, generalised rather than copied.
   - It drives tailscaled through the bundled `tailscale` CLI (`status --json`, `serve`, `funnel`, login), using `os/exec`.
   - It publishes a status on the bus: `off`, `starting`, `needs_login`, `needs_funnel_approval`, `online` or `unreachable`.
   - Only `internal/remote` (plus the wiring and the test kit) may know Tailscale. depguard enforces this, as for the adapters.
   - It uses the injected clock.

7. **Exempt from G-18**, like Sensibo: remote access needs the internet. When the internet or Tailscale is down, only remote access stops, and it recovers by itself. The LAN UI at `thin-ha.local` and automations are unaffected (principle 3).

8. **Backups (M5) include the tailscale state**, so a restored hub keeps its URL. It is a secret, like the Zigbee network key.

9. **Packaging:** the arm64 `tailscaled` and `tailscale` binaries are bundled with pinned checksums. They are a bundled component like Node and Z2M, not a Go dependency. G-13 doesn't change.

## Feature admission (requirements §2.3)
- **Core job:** control, from anywhere.
- **Used by most target users:** yes. Controlling the home from outside is one of the most asked-for hub features.
- **G-01–G-22:** S-7 measures G-01, G-02, G-03 and G-07 with remote access on before any MR code. If G-01 doesn't fit, that gets a recorded decision; memory is never capped (principle 7). G-18 doesn't apply (point 7).
- **No breaking change:** the new routes, session and token fields, and settings are additive.
- **Dependencies:** no new Go dependency. The QR code for the setup screen comes from a hand-written encoder or one small library, chosen in S-7 and recorded in `docs/dependencies.md` if it is a library.
- **Configured in the UI:** Settings › Remote access, from signing in to Tailscale to the QR code for the phone.

## Alternatives considered
| Option | Why not |
|---|---|
| Keep it out of scope (Tailscale or WireGuard on every phone) | Needs a VPN app on every phone; the owner wants that only as the fallback. It stays available as mode `tailnet`. |
| Cloudflare Tunnel (`cloudflared` sidecar) | Also outbound-only and works behind CGNAT, but the user needs their own domain, Cloudflare decrypts the traffic, and the VPN fallback would be a second product. It is the fallback plan if S-7 fails. |
| Port forward + Let's Encrypt (ACME in the core) + dynamic DNS | No third party, but it fails behind CGNAT, needs router changes (G-16), and puts the Pi directly on the internet. |
| A relay run by the project | No setup for users, but it is a cloud service the project would have to run and pay for, which §3.11 rules out ("Nabu Casa: Never"), and a single point of failure. |
| Embed Tailscale in the core (`tsnet`) | One process, but a large dependency tree in the core binary (G-13, the 40 MB binary budget), and Tailscale's code would share the core's process and fate. |
| TOTP required for remote logins | Considered; the owner chose to keep TOTP optional. |

## Consequences
- The core gets its first inbound path from the internet. The security checklist review (dev-guidelines §9.3, with the 24 h wait) is part of MR's exit, and the G-19 endpoint scan runs against both listeners.
- While remote access is on, there is outbound traffic to Tailscale's control plane and relays. NFR-11 lists it.
- One more optional child process. arch §3.1, §11 and the system health page cover it.
- The remote URL and `thin-ha.local` are different origins, so each needs its own login and PWA install. The remote one has a trusted certificate, so it is the easier one to install on iOS.
- The milestones after MR release one minor version later than planned.
- If S-7 fails its points 1–3, this decision is re-opened before any MR code.
