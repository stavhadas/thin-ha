package sim

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"time"
)

// Builtin holds the scenarios and fixtures shipped in this repository.
//
//go:embed scenarios fixtures
var Builtin embed.FS

// Scenario is a simulated Zigbee network (testing.md §5.2).
type Scenario struct {
	Name        string           `json:"name"`
	Description string           `json:"description"`
	Bridge      Bridge           `json:"bridge"`
	Devices     []ScenarioDevice `json:"devices"`
	// Joins are devices that join, one after another, once permit-join is
	// opened. Each waits its After from the moment permit-join opens.
	Joins []Join `json:"joins"`
	// Yeelights are simulated Yeelight lights on the LAN (sim/yeelight).
	// The core adds them when pairing opens (decision 0013).
	Yeelights []YeelightDevice `json:"yeelights"`
	// Sensibos are pods on a simulated Sensibo account (sim/sensibo). The
	// core adds them when pairing opens (decision 0014).
	Sensibos []SensiboDevice `json:"sensibos"`

	fixtures map[string]Fixture
}

// YeelightDevice is one simulated Yeelight: its LAN id ("0x" + 16 hex) and
// model ("ceilb", "color4", or another for a plain dimmable light).
type YeelightDevice struct {
	ID    string `json:"id"`
	Model string `json:"model"`
}

// SensiboDevice is one simulated Sensibo Sky: its pod ID and room name.
type SensiboDevice struct {
	ID   string `json:"id"`
	Room string `json:"room"`
}

// Bridge is what the simulated Z2M reports about itself on bridge/info.
type Bridge struct {
	Version     string          `json:"version"`
	Coordinator json.RawMessage `json:"coordinator"`
}

// ScenarioDevice places one fixture on the network. Its friendly name is its
// IEEE address, as the core configures Z2M (arch §5.3).
type ScenarioDevice struct {
	Fixture string `json:"fixture"`
	IEEE    string `json:"ieee"`
	// Offline starts the device unavailable.
	Offline bool `json:"offline"`
	// Flap, if set, takes the device offline again and again (FR-05, U-5).
	Flap *Flap `json:"flap,omitempty"`
	// Report, if set, makes the device report its state periodically, as
	// real sensors and metering plugs do (load scenarios, G-07).
	Report *Report `json:"report,omitempty"`
}

// Report sends the device's whole state every Every, after moving its Walk
// properties and maybe switching its Cycle properties. The randomness is
// seeded by the IEEE address, so a scenario always plays the same way.
type Report struct {
	Every Duration         `json:"every"`
	Walk  map[string]Walk  `json:"walk"`
	Cycle map[string]Cycle `json:"cycle"`
}

// Walk moves a number by -Step, 0 or +Step each report, within [Min, Max].
type Walk struct {
	Min  float64 `json:"min"`
	Max  float64 `json:"max"`
	Step float64 `json:"step"`
}

// Cycle switches a property to the next of Values with probability Chance
// each report.
type Cycle struct {
	Values []any   `json:"values"`
	Chance float64 `json:"chance"`
}

func (r *Report) check() error {
	if r.Every <= 0 {
		return errors.New("report needs every > 0")
	}
	for k, w := range r.Walk {
		if w.Step <= 0 || w.Min >= w.Max {
			return fmt.Errorf("report walk %s needs step > 0 and min < max", k)
		}
	}
	for k, c := range r.Cycle {
		if len(c.Values) < 2 || c.Chance <= 0 || c.Chance > 1 {
			return fmt.Errorf("report cycle %s needs 2+ values and 0 < chance <= 1", k)
		}
	}
	return nil
}

// Flap is a device that drops off the network for Down once every Every,
// counted from the start of the simulation.
type Flap struct {
	Every Duration `json:"every"`
	Down  Duration `json:"down"`
}

// Interview outcomes for a Join.
const (
	InterviewSuccessful  = "successful"
	InterviewUnsupported = "unsupported"
	InterviewFailed      = "failed"
)

// Join is a device that joins while permit-join is open.
type Join struct {
	Fixture   string   `json:"fixture"`
	IEEE      string   `json:"ieee"`
	After     Duration `json:"after"`
	Interview string   `json:"interview"` // successful (default), unsupported or failed
}

// Duration is a time.Duration written as a Go duration string ("10s").
type Duration time.Duration

// UnmarshalJSON parses "10s".
func (d *Duration) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	v, err := time.ParseDuration(s)
	if err != nil {
		return err
	}
	*d = Duration(v)
	return nil
}

// Fixture is one device model: its bridge/devices entry (without the
// per-device ieee_address and friendly_name) and a sample state payload.
type Fixture struct {
	Synthetic bool                       `json:"synthetic"`
	Note      string                     `json:"note"`
	Device    map[string]json.RawMessage `json:"device"`
	State     map[string]any             `json:"state"`
}

var ieeeRE = regexp.MustCompile(`^0x[0-9a-f]{16}$`)

// Load reads the scenario at name in fsys. Fixtures are read from the
// fixtures directory next to the scenario's directory.
func Load(fsys fs.FS, name string) (*Scenario, error) {
	sc := &Scenario{fixtures: map[string]Fixture{}}
	if err := readJSON(fsys, name, sc); err != nil {
		return nil, err
	}
	if len(sc.Devices)+len(sc.Joins) == 0 {
		return nil, fmt.Errorf("sim: %s: no devices", name)
	}

	fixtureDir := path.Join(path.Dir(name), "..", "fixtures")
	ieees := map[string]bool{}
	check := func(what string, i int, fixture, ieee string) error {
		switch {
		case !ieeeRE.MatchString(ieee):
			return fmt.Errorf("sim: %s: %s %d: ieee %q is not 0x + 16 lowercase hex digits", name, what, i, ieee)
		case ieees[ieee]:
			return fmt.Errorf("sim: %s: %s %d: duplicate ieee", name, what, i)
		}
		ieees[ieee] = true
		if _, ok := sc.fixtures[fixture]; ok {
			return nil
		}
		var f Fixture
		if err := readJSON(fsys, path.Join(fixtureDir, fixture+".json"), &f); err != nil {
			return err
		}
		if f.Device == nil || f.State == nil {
			return fmt.Errorf("sim: fixture %s: needs both device and state", fixture)
		}
		sc.fixtures[fixture] = f
		return nil
	}
	for i, d := range sc.Devices {
		if err := check("device", i, d.Fixture, d.IEEE); err != nil {
			return nil, err
		}
		if f := d.Flap; f != nil && (f.Down <= 0 || f.Every <= f.Down) {
			return nil, fmt.Errorf("sim: %s: device %d: flap needs 0 < down < every", name, i)
		}
		if d.Report != nil {
			if err := d.Report.check(); err != nil {
				return nil, fmt.Errorf("sim: %s: device %d: %w", name, i, err)
			}
		}
	}
	for i, j := range sc.Joins {
		switch j.Interview {
		case "":
			sc.Joins[i].Interview = InterviewSuccessful
		case InterviewSuccessful, InterviewUnsupported, InterviewFailed:
		default:
			return nil, fmt.Errorf("sim: %s: join %d: unknown interview %q", name, i, j.Interview)
		}
		if err := check("join", i, j.Fixture, j.IEEE); err != nil {
			return nil, err
		}
	}
	return sc, nil
}

// LoadFile loads a scenario from a file on disk, laid out like sim/:
// <dir>/scenarios/<name>.json with fixtures in <dir>/fixtures/.
func LoadFile(file string) (*Scenario, error) {
	abs, err := filepath.Abs(file)
	if err != nil {
		return nil, fmt.Errorf("sim: %w", err)
	}
	root := filepath.Dir(filepath.Dir(abs))
	rel, err := filepath.Rel(root, abs)
	if err != nil {
		return nil, fmt.Errorf("sim: %w", err)
	}
	return Load(os.DirFS(root), filepath.ToSlash(rel))
}

func readJSON(fsys fs.FS, name string, v any) error {
	b, err := fs.ReadFile(fsys, name)
	if err != nil {
		return fmt.Errorf("sim: %w", err)
	}
	if err := json.Unmarshal(b, v); err != nil {
		var se *json.SyntaxError
		if errors.As(err, &se) {
			return fmt.Errorf("sim: %s: offset %d: %w", name, se.Offset, err)
		}
		return fmt.Errorf("sim: %s: %w", name, err)
	}
	return nil
}
