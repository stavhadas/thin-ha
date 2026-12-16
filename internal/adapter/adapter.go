// Package adapter defines the Adapter interface and the shared types every
// device adapter implements (AC-04, arch §5.1). Nothing outside adapter/z2m
// knows about Zigbee2MQTT: adapters speak in entity-model terms (domains,
// states, commands), so protocol formats never reach the core.
package adapter

import (
	"context"
	"errors"
	"time"
)

// Adapter statuses (api/openapi.yaml ZigbeeStatus.adapter_status).
const (
	StatusStarting = "starting"
	StatusReady    = "ready"
	StatusDegraded = "degraded"
	StatusDown     = "down"
)

// Interview states of a device.
const (
	InterviewPending    = "interviewing"
	InterviewSuccessful = "successful"
	InterviewFailed     = "failed"
)

// Power sources (api/openapi.yaml Device.power_source).
const (
	PowerMains   = "mains"
	PowerBattery = "battery"
	PowerUnknown = "unknown"
)

// Errors a command can fail with.
var (
	// ErrUnavailable: the adapter is not ready.
	ErrUnavailable = errors.New("adapter unavailable")
	// ErrNotSupported: the device can't do this.
	ErrNotSupported = errors.New("not supported by the device")
	// ErrTimeout: the adapter didn't answer a request in time.
	ErrTimeout = errors.New("adapter request timed out")
	// ErrRejected: the radio stack refused the request, e.g. a device that
	// didn't answer a leave request.
	ErrRejected = errors.New("adapter request rejected")
	// ErrUnknownDevice: the adapter doesn't know the device or capability.
	ErrUnknownDevice = errors.New("unknown device")
	// ErrBadCredential: the service behind the adapter refused its
	// credential (a cloud API key).
	ErrBadCredential = errors.New("credential refused")
)

// Adapter is one device integration (arch §5.1, narrowed to what M1 uses).
type Adapter interface {
	// Name is the adapter's ID, stored on each device ("zigbee").
	Name() string
	// Run connects and handles messages until ctx is cancelled.
	Run(ctx context.Context) error
	// Status reports the adapter's current state.
	Status() Status
	// Devices returns the current device list with capabilities.
	Devices() []Device
	// PermitJoin opens pairing for seconds (1–254), or closes it with 0.
	PermitJoin(ctx context.Context, seconds int) error
	// Command sends a validated domain command to a device. It returns once
	// the command has been sent, not once the device has changed.
	Command(ctx context.Context, cmd Command) error
	// RemoveDevice asks the device to leave the network and forgets it.
	// With force the device is forgotten even if it doesn't answer.
	RemoveDevice(ctx context.Context, id string, force bool) error
	// Events delivers what happens, in order. It is closed when Run returns.
	Events() <-chan Event
}

// Credentialed is an adapter that needs an account credential, such as a
// cloud API key, to work (decision 0014). The core keeps the credential in
// its settings and hands it over at start and when the user changes it.
type Credentialed interface {
	// SetCredential checks a credential with the service and uses it from
	// now on; "" removes it. A refused credential returns ErrBadCredential
	// and leaves the old one in place.
	SetCredential(ctx context.Context, secret string) error
	// HasCredential reports whether a credential is set.
	HasCredential() bool
}

// Status is the adapter's state (FR-05, FR-01).
type Status struct {
	State           string // StatusStarting …
	Reason          string // why it is not ready; "" when ready
	PermitJoin      bool
	PermitJoinUntil time.Time // zero when closed
	Coordinator     Coordinator
	Network         Network
}

// Coordinator describes the radio.
type Coordinator struct {
	Family   string // e.g. "ember", "zstack"
	Firmware string
	Port     string
}

// Network is the Zigbee network identity, without the key.
type Network struct {
	Channel  int
	PanID    int
	ExtPanID string
}

// Device is a device as its adapter sees it.
type Device struct {
	ID           string // stable protocol-level ID (Zigbee: IEEE "0x00158d0001a2b3c4")
	Manufacturer string
	Model        string
	Description  string
	// Name is a default name for a new device, e.g. the room the user gave
	// it in the vendor's app; "" names it after manufacturer and model.
	Name         string
	Firmware     string
	PowerSource  string // PowerMains …
	Interview    string // InterviewPending …
	Supported    bool   // false: unknown device, no capabilities
	Capabilities []Capability
}

// Capability is one thing a device can do or report. Each becomes an entity
// (arch §5.4).
type Capability struct {
	Key         string // entity object_id suffix, unique per device ("switch_left")
	Domain      string // entity-model §4 ("light", "switch", "binary_sensor")
	DeviceClass string
	Label       string // names the entity ("Left"); "" for the device's main entity
	Hidden      bool
	// Attributes are static, per-device attributes (entity-model §4), e.g.
	// supported_color_modes and the color temperature range of a light.
	Attributes map[string]any
}

// Value is the reported state of one capability.
type Value struct {
	Key        string
	State      any // entity-model state: "on", "off", a number, …
	Attributes map[string]any
}

// Command is a domain command for one capability (entity-model §4). Params
// are already validated against the domain.
type Command struct {
	DeviceID string
	Key      string
	Name     string // turn_on, turn_off, toggle
	Params   map[string]any
}

// Event kinds.
const (
	// EventStatus: Status() changed (including permit-join).
	EventStatus = "status"
	// EventDevices: Devices() changed.
	EventDevices = "devices"
	// EventState: a device reported Values.
	EventState = "state"
	// EventAvailability: a device went online or offline.
	EventAvailability = "availability"
	// EventJoined: a device joined the network.
	EventJoined = "joined"
	// EventInterview: an interview started or ended (Interview, Supported).
	EventInterview = "interview"
	// EventLeft: a device left the network.
	EventLeft = "left"
)

// Event is something that happened on an adapter.
type Event struct {
	Kind      string
	At        time.Time
	DeviceID  string
	Values    []Value // EventState
	Available bool    // EventAvailability
	Interview string  // EventInterview: InterviewPending, InterviewSuccessful or InterviewFailed
	Supported bool    // EventInterview, when successful
}
