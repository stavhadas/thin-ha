// Throwaway spike S-7 (docs/spikes/S-7.md). A separate module so the core's
// ./... lint, test and budget gates never see it.
module github.com/stavhadas/thin-ha/spikes/s7-tailscale

go 1.27.0

require github.com/coder/websocket v1.8.16
