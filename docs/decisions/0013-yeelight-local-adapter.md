# 0013 — Yeelight: a local adapter now, paired by the hub, no cloud

| | |
|---|---|
| Status | Accepted |
| Date | 2026-12-15 |
| Changes | [requirements.md §3.1, §3.2](../requirements.md#31-device-connectivity), [roadmap.md](../roadmap.md) (milestone MY; M4–M6 releases move up one minor), [arch.md §5.1](../arch.md#51-adapter-interface), [entity-model.md §1.1](../entity-model.md#11-device-id) |
| Related | [0007](0007-future-device-support.md) · AC-04 · principle 3 (local first) · [S-5](../spikes/S-5.md) |

## Context
[Decision 0007](0007-future-device-support.md) made Yeelight a named "Later" exception. The owner wants their Yeelights (two `ceilb` ceiling lights with an ambient light, one `color4` bulb) in the hub before the next features. They want the hub to pair the devices itself, without Yeelight's or Xiaomi's servers, and asked about a cloud fallback.

What is possible (research and spike S-5, 2026-12-15):
- **Yeelight's LAN protocol** (discovery on 239.255.255.250:1982, JSON over TCP 55443, state pushed as `props` notifications) controls a device fully, with no cloud. It works only while the device's "LAN control" setting is on. That setting is off on a fresh device and can be lost.
- **Pairing without the app works.** A reset device opens a `yeelink-light-*` hotspot and reveals its miIO token there. The Pi joins the hotspot, turns LAN control on over miIO (`set_ps cfg_lan_ctrl 1`) and sends the home Wi-Fi (`miIO.config_router`). The device then joins the Wi-Fi with LAN control on, also after a power cycle. The token changes during provisioning, so this order matters, and the token isn't needed afterwards.
- **Cloud:** Yeelight's official cloud API needs partner approval. Xiaomi's cloud API is unofficial. Home Assistant's own Yeelight integration is LAN-only too.

## Decision
1. **Yeelight moves from Later to v1**, as milestone MY (`0.4.0`) before M4. The general "local Wi-Fi integrations" row stays Never; Yeelight stays a named exception.
2. **The core runs several adapters.** Zigbee stays the primary one (`GET /zigbee` is unchanged). Commands, removal and availability follow each device's own adapter, pairing opens on all of them, and `GET /adapters` lists them (arch §5.1).
3. **`internal/adapter/yeelight` uses only the LAN protocol** at runtime. Its discovery on 1982 is a named exception to the "SSDP discovery: Never" row (requirements §3.2). Device IDs are the LAN `id` (`0x` + 16 hex), which fits the existing device ID format.
4. **The hub pairs devices itself:** it joins a reset device's hotspot for about 15–20 s, turns LAN control on, hands over the home Wi-Fi and returns. Because the reference Pi is on Wi-Fi, the hub is off the LAN for that time; a systemd timer armed before leaving brings it back even if the core dies. The home Wi-Fi password is typed by the owner for each pairing, used once and never stored or logged; the token is used only on the hotspot and never stored.
5. **No cloud at all**, not even to fetch a token once (the owner's choice). A device that can't be paired this way and has no LAN control is unsupported.
6. No new runtime dependency: the LAN protocol and the miIO codec use the Go standard library (G-13 unchanged).

## Feature admission (requirements §2.3)
- Core job: connect and control the owner's lights.
- Used by most target users: no; accepted as the owner's named exception, as in 0007.
- G-01–G-22: the adapter is small, mostly idle TCP connections; the G-xx checks run at the MY exit on the rig.
- No breaking change: `GET /adapters` is additive; `POST /zigbee/permit_join` keeps its shape.
- No new dependency.
- Configured in the UI: adding and pairing happen in Add device.

## Alternatives considered
| Option | Why not |
|---|---|
| Xiaomi cloud as a runtime fallback | Unofficial API, stored account credentials, internet needed; the owner rejected it. |
| Xiaomi cloud once, to fetch tokens | Rejected by the owner, and not needed: S-5 showed the hub can pair without it. |
| Ask the owner to turn on LAN control in the Yeelight app | Still possible for a device that is already set up, but it needs the vendor app and account; pairing from the hub needs neither. |
| Control over miIO with a token | The token changes on provisioning and can't be learned without the cloud. |
| Keep Yeelight as Later | The owner wants it now. |

## Consequences
- The hub changes its own Wi-Fi connection during pairing. It needs NetworkManager rights for its service user (a polkit rule in the package) and an in-memory connection profile, so pairing writes nothing to the SD card.
- `cmd/thin-ha` wires two adapters; `internal/testkit` and the simulator get a fake Yeelight.
- The milestones after MY release one minor version later than planned.
