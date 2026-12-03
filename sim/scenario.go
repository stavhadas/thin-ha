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

	fixtures map[string]Fixture
}

// Bridge is what the simulated Z2M reports about itself on bridge/info.
type Bridge struct {
	Version     string          `json:"version"`
	Coordinator json.RawMessage `json:"coordinator"`
}

// ScenarioDevice places one fixture on the network.
type ScenarioDevice struct {
	Fixture      string `json:"fixture"`
	IEEE         string `json:"ieee"`
	FriendlyName string `json:"friendly_name"`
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
	if len(sc.Devices) == 0 {
		return nil, fmt.Errorf("sim: %s: no devices", name)
	}

	fixtureDir := path.Join(path.Dir(name), "..", "fixtures")
	ieees, names := map[string]bool{}, map[string]bool{}
	for i, d := range sc.Devices {
		switch {
		case !ieeeRE.MatchString(d.IEEE):
			return nil, fmt.Errorf("sim: %s: device %d: ieee %q is not 0x + 16 lowercase hex digits", name, i, d.IEEE)
		case d.FriendlyName == "":
			return nil, fmt.Errorf("sim: %s: device %d: friendly_name is empty", name, i)
		case ieees[d.IEEE] || names[d.FriendlyName]:
			return nil, fmt.Errorf("sim: %s: device %d: duplicate ieee or friendly_name", name, i)
		}
		ieees[d.IEEE], names[d.FriendlyName] = true, true

		if _, ok := sc.fixtures[d.Fixture]; ok {
			continue
		}
		var f Fixture
		if err := readJSON(fsys, path.Join(fixtureDir, d.Fixture+".json"), &f); err != nil {
			return nil, err
		}
		if f.Device == nil || f.State == nil {
			return nil, fmt.Errorf("sim: fixture %s: needs both device and state", d.Fixture)
		}
		sc.fixtures[d.Fixture] = f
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
