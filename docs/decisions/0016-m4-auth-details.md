# 0016 — M4: login, HTTPS with a local CA, and how the security review works

| | |
|---|---|
| Status | Accepted |
| Date | 2026-12-18 |
| Changes | [arch.md §3, §10](../arch.md#10-security-architecture-g-19-nfr-06), [contracts.md §2.5, §2.8](../contracts.md#28-authentication--roles), [ws-protocol.md §2, §6](../ws-protocol.md), [package.md §7.1](../package.md#7-install-modes), [dev-guidelines.md §9.3](../dev-guidelines.md#93-security-sensitive-changes) (how it is met) |
| Related | FR-20 · FR-60–FR-65 · FR-70 · FR-71 · FR-102 · G-19 · [0006](0006-m1-scope-adjustments.md) (ends its point 3) · [0015](0015-remote-access-tailscale-funnel.md) |

## Context
M4 adds users, login and HTTPS. Most of it was specified already. These are the points the specs left open, or that turned out differently.

A phone installs the PWA (FR-20) only from a page whose certificate it trusts. `thin-ha.local` can't have a public certificate, so the phone has to be told to trust the hub once. If it trusts the certificate itself, it must be told again each time the certificate is renewed or the hub's address changes.

## Decision
1. **The hub has its own certificate authority (CA).**
   - The first start with HTTPS creates a CA (ECDSA P-256, 20 years) and a certificate signed by it (1 year) for `thin-ha.local`, `<hostname>.local`, `localhost` and the hub's private addresses.
   - The hub renews the certificate by itself: when fewer than 30 days remain, or when the hostname or addresses change. A phone that trusts the CA notices nothing.
   - The CA can sign **only** for names under `.local`, `localhost` and private addresses (critical name constraints). A stolen CA key can't be used to imitate a site on the internet.
   - `GET /api/v1/system/tls/ca.pem` is public: it holds no secret, and a phone needs it before anyone can log in safely.
   - An uploaded certificate (FR-64) is used instead of the hub's own until it is removed. If it stops being usable (expired, or the file is damaged), the hub goes back to its own.
   - In `TlsInfo`, `self_signed` means "the hub's own", not uploaded.

2. **HTTPS is on where `--https` is given, which the systemd unit does.** Then port 80 only redirects, unless `network.http_enabled` is on. Its default changes from on to off; until now nothing used it. Without `--https`, the core serves plain HTTP: for development, tests and benchmarks.

3. **The session cookie has a different name over plain HTTP:** `thinha_session_http`, without `Secure`. A browser that holds a `Secure` cookie refuses to let an insecure page replace it, so with one name, logging in over HTTP after HTTPS would fail silently. A session started on one scheme isn't sent on the other.

4. **No user, no rights.** A call into `service` without a principal is refused. Callers inside the hub (automations, device links) say explicitly that they act for the system.

5. **`thin-ha reset-password <username>`**, run over SSH, sets a new random password and prints it. It ends that user's sessions. It is the only way back in when the only admin forgets their password; the API has none. It also works while the hub runs.

6. **The hostname and avahi move from M6 to M4** in `install.sh`, because `https://thin-ha.local` needs them (FR-71). The installer changes the hostname only if it is still Raspberry Pi OS's default.

7. **The review of dev-guidelines §9.3 without pull requests.** Commits go directly to `main`, so there is no open PR to wait on. Instead, the second pass against dev-guidelines §7 happens at least 24 hours after the security-sensitive commits, and **before the release tag**. `v0.6.0` isn't tagged without it.

## Alternatives considered
| Option | Why not |
|---|---|
| A self-signed certificate without a CA | Every renewal and every new IP address means a new warning and a new step on every phone. |
| A public certificate (Let's Encrypt) | Needs a domain and internet access, against principle 3. Remote access gets one through Tailscale (0015); a user with a domain can upload one. |
| Always HTTPS, also in development | Every script and test would need the CA, for no gain: they run on loopback. |
| `__Host-` cookie prefix | Doesn't work over plain HTTP, and the contract already names the cookie. |
| A password reset in the UI | Without e-mail or a second device there is nothing to prove who asks. Access to the Pi over SSH is that proof. |
