# Changelog

All notable changes to thin-HA are recorded here, in [Keep a Changelog](https://keepachangelog.com/) format. Versions follow [SemVer](docs/versioning.md). Each release entry uses the sections listed in [versioning.md §9.4](docs/versioning.md#94-changelog).

## [Unreleased]
### Breaking changes
None.
### Added
- `thin-ha serve` and `thin-ha version`. `GET /health` answers with the status, version and uptime.
- Web UI scaffold, embedded in the core binary: shows the core version from `/health`.
- Embedded MQTT broker on `127.0.0.1:1883` (`serve --mqtt`); it refuses non-loopback addresses.
- `serve --sim <scenario>` runs a Zigbee2MQTT simulator for development and tests.
- Project licence: Apache-2.0 ([decision 0001](docs/decisions/0001-license-apache-2.0.md)).
