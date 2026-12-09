# 0007 — Future device support: Yeelight and Sensibo as Later, Zigbee bulbs and contact sensors in M3

| | |
|---|---|
| Status | Accepted |
| Date | 2026-12-09 |
| Changes | [requirements.md §3.1](../requirements.md#31-device-connectivity), [roadmap.md §7](../roadmap.md#7-after-10-v1x-candidates) |
| Related | requirements principle 3 (local first), G-18, AC-04 · [0006](0006-m1-scope-adjustments.md) |

## Context
The owner's home has devices beyond the Zigbee switches used in the spikes:
- **Yeelight bulbs.** Wi-Fi, with a documented local LAN protocol.
- **An air conditioner controlled by a Sensibo pod.** Sensibo offers only a cloud API.
- Zigbee bulbs and contact sensors are wanted too.

requirements §3.1 puts local Wi-Fi integrations and cloud integrations under **Never**. The owner wants Yeelight and Sensibo supported eventually, with no work on them now.

## Decision
1. **Yeelight** becomes **Later**: a possible second adapter behind the `Adapter` interface (AC-04), talking Yeelight's local LAN protocol. The general "local Wi-Fi integrations" row stays Never; this is a named exception.
2. **Sensibo** becomes **Later**, and it is the owner's way to control the AC. It is a cloud integration, so:
   - it works only with internet access and is **exempt from G-18** (offline features)
   - its failure must never affect anything else (principle 4)
   - it is an explicit exception to principle 3 (local first); the general cloud row stays Never
3. **Zigbee bulbs and contact sensors** need no decision. They're covered in v1 by M3 (FR-03 reference devices, the `light` and `binary_sensor` domains), and M1 already maps both. Buying one of each before M3 lets M3 test them on the rig.
4. Each of the two Later items goes through the feature admission rule (requirements §2.3) when it is scheduled. Nothing is built for them in v1.

## Alternatives considered
| Option | Why not |
|---|---|
| Keep them Never | The owner wants them eventually; the exception is narrow and named. |
| Put them into v1 or v1.x now | The owner doesn't need them yet, and each is a separate maintenance burden. |
| Replace the AC control with a Zigbee IR blaster | Possible, and in v1 scope through the `climate` domain (M3), but the owner already uses the Sensibo. |

## Consequences
- The adapter interface (arch §5.1) should stay protocol-neutral, as AC-04 already requires; no Zigbee types outside `adapter/z2m`.
- Supporting Sensibo later means a first outbound internet connection from the core. That needs its own security review (outbound allow-listing, credential storage) when it is scheduled.
