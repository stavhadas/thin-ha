package supervisor

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Settings is the part of the store the supervisor uses.
type Settings interface {
	Setting(ctx context.Context, key string) (json.RawMessage, bool, error)
	PutSetting(ctx context.Context, key string, value json.RawMessage) error
}

// Settings keys (arch §6.1 settings).
const (
	KeyNetwork     = "zigbee.network"
	KeyCredentials = "mqtt.z2m_credentials" //nolint:gosec // a settings key, not a secret
)

// DefaultChannel avoids the busiest Wi-Fi channels (1, 6, 11 overlap Zigbee
// 11–24).
const DefaultChannel = 25

// Network is the Zigbee network identity. It is generated once by the core,
// never by Z2M (GENERATE), so it is in core backups (G-20, FR-06).
type Network struct {
	Key      []int `json:"network_key"` // 16 bytes
	PanID    int   `json:"pan_id"`
	ExtPanID []int `json:"ext_pan_id"` // 8 bytes
	Channel  int   `json:"channel"`
}

// Credentials are the MQTT username and password Z2M connects with.
type Credentials struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// EnsureNetwork returns the stored network identity, generating it on the
// first call.
func EnsureNetwork(ctx context.Context, s Settings) (Network, error) {
	var n Network
	ok, err := load(ctx, s, KeyNetwork, &n)
	if err != nil || ok {
		return n, err
	}
	n = Network{Key: randomBytes(16), ExtPanID: randomBytes(8), Channel: DefaultChannel}
	pan, err := rand.Int(rand.Reader, big.NewInt(0xFFF0))
	if err != nil {
		return n, fmt.Errorf("supervisor: %w", err)
	}
	n.PanID = int(pan.Int64()) + 1
	return n, save(ctx, s, KeyNetwork, n)
}

// EnsureCredentials returns the stored MQTT credentials for Z2M, generating
// them on the first call. The broker needs them before it starts.
func EnsureCredentials(ctx context.Context, s Settings) (Credentials, error) {
	var c Credentials
	ok, err := load(ctx, s, KeyCredentials, &c)
	if err != nil || ok {
		return c, err
	}
	b := make([]byte, 24)
	_, _ = rand.Read(b) // never fails (crypto/rand)
	c = Credentials{Username: "z2m", Password: hex.EncodeToString(b)}
	return c, save(ctx, s, KeyCredentials, c)
}

func load(ctx context.Context, s Settings, key string, v any) (bool, error) {
	raw, ok, err := s.Setting(ctx, key)
	if err != nil || !ok {
		return false, err
	}
	if err := json.Unmarshal(raw, v); err != nil {
		return false, fmt.Errorf("supervisor: setting %s: %w", key, err)
	}
	return true, nil
}

func save(ctx context.Context, s Settings, key string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("supervisor: %w", err)
	}
	return s.PutSetting(ctx, key, b)
}

func randomBytes(n int) []int {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	out := make([]int, n)
	for i, v := range b {
		out[i] = int(v)
	}
	return out
}

// Coordinator is a detected USB coordinator.
type Coordinator struct {
	Port    string // stable /dev/serial/by-id path
	Adapter string // Z2M serial.adapter: ember, zstack, deconz
}

// knownSticks maps by-id name fragments to Z2M adapter types. The by-id name
// carries the USB vendor and product strings.
var knownSticks = []struct{ match, adapter string }{
	{"Dongle_Plus_V2", "ember"},
	{"ZBDongle-E", "ember"},
	{"SkyConnect", "ember"},
	{"EFR32", "ember"},
	{"ConBee", "deconz"},
	{"conbee", "deconz"},
	{"Dongle_Plus", "zstack"},
	{"ZBDongle-P", "zstack"},
	{"CC26", "zstack"},
}

// Detect finds the coordinator in dir (/dev/serial/by-id). port and
// adapterType override detection when set.
func Detect(dir, port, adapterType string) (Coordinator, bool) {
	if port == "" {
		entries, _ := os.ReadDir(dir)
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			names = append(names, e.Name())
		}
		slices.Sort(names)
		for _, name := range names {
			if t := stickType(name); t != "" {
				return Coordinator{Port: filepath.Join(dir, name), Adapter: orDefault(adapterType, t)}, true
			}
		}
		return Coordinator{}, false
	}
	if _, err := os.Stat(port); err != nil {
		return Coordinator{}, false
	}
	t := orDefault(adapterType, stickType(filepath.Base(port)))
	return Coordinator{Port: port, Adapter: t}, t != ""
}

func stickType(name string) string {
	for _, k := range knownSticks {
		if strings.Contains(name, k.match) {
			return k.adapter
		}
	}
	return ""
}

func orInt(n, def int) int {
	if n <= 0 {
		return def
	}
	return n
}

func orDefault(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

// KeyZigbee is the settings key of the zigbee section of Settings
// (api/openapi.yaml); the service writes it, the supervisor reads it.
const KeyZigbee = "settings.zigbee"

// Availability is when Z2M marks a device offline (FR-05).
type Availability struct {
	MainsTimeoutMin int `json:"mains_timeout_min"` // mains-powered devices, minutes
	BatteryTimeoutH int `json:"battery_timeout_h"` // battery devices, hours
}

// DefaultAvailability is FR-05's 10 minutes for mains and 25 hours for
// battery devices.
var DefaultAvailability = Availability{MainsTimeoutMin: 10, BatteryTimeoutH: 25}

// LoadAvailability reads the availability settings, or the defaults.
func LoadAvailability(ctx context.Context, s Settings) (Availability, error) {
	var z struct {
		Availability *Availability `json:"availability"`
	}
	ok, err := load(ctx, s, KeyZigbee, &z)
	if err != nil || !ok || z.Availability == nil {
		return DefaultAvailability, err
	}
	a := *z.Availability
	if a.MainsTimeoutMin <= 0 {
		a.MainsTimeoutMin = DefaultAvailability.MainsTimeoutMin
	}
	if a.BatteryTimeoutH <= 0 {
		a.BatteryTimeoutH = DefaultAvailability.BatteryTimeoutH
	}
	return a, nil
}

// Z2MConfig is what the core writes as Z2M's configuration.yaml (arch §5.3).
type Z2MConfig struct {
	BaseTopic    string
	MQTTServer   string
	Credentials  Credentials
	Coordinator  Coordinator
	Network      Network
	Availability Availability
}

// Render returns the configuration as JSON, which is valid YAML.
func (c Z2MConfig) Render() ([]byte, error) {
	serial := map[string]any{"port": c.Coordinator.Port, "adapter": c.Coordinator.Adapter}
	if c.Coordinator.Adapter == "ember" {
		serial["baudrate"], serial["rtscts"] = 115200, false
	}
	cfg := map[string]any{
		"version":       4,
		"homeassistant": map[string]any{"enabled": false},
		"frontend":      map[string]any{"enabled": false},
		"mqtt": map[string]any{
			"base_topic": c.BaseTopic, "server": c.MQTTServer,
			"user": c.Credentials.Username, "password": c.Credentials.Password,
		},
		"serial": serial,
		"availability": map[string]any{"enabled": true,
			"active":  map[string]any{"timeout": orInt(c.Availability.MainsTimeoutMin, DefaultAvailability.MainsTimeoutMin)},
			"passive": map[string]any{"timeout": 60 * orInt(c.Availability.BatteryTimeoutH, DefaultAvailability.BatteryTimeoutH)}},
		"advanced": map[string]any{
			"log_output": []string{"console"}, "log_level": "info",
			"channel": c.Network.Channel, "pan_id": c.Network.PanID,
			"ext_pan_id": c.Network.ExtPanID, "network_key": c.Network.Key,
			// Decision 0003: the core keeps the last state; Z2M's copy only adds SD writes.
			"cache_state_persistent": false,
		},
		"ota": map[string]any{"disable_automatic_update_check": true},
	}
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("supervisor: %w", err)
	}
	return append(b, '\n'), nil
}
