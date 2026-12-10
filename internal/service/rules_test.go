package service

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stavhadas/thin-ha/internal/rules"
)

// TestFixturesAgreeWithSchemas runs every schemas/examples fixture through
// the Go validators: the valid ones pass and the invalid ones fail, as
// they do for Ajv (CT-2).
func TestFixturesAgreeWithSchemas(t *testing.T) {
	shape := rules.ShapeOnly(func(domain, name string, params map[string]any) *rules.Problem {
		return CheckCommand(domain, name, params, nil)
	})
	parse := map[string]func(json.RawMessage) []rules.Problem{
		"automation-": func(raw json.RawMessage) []rules.Problem { _, p := rules.ParseAutomation(raw, shape); return p },
		"scene-":      func(raw json.RawMessage) []rules.Problem { _, p := rules.ParseScene(raw, shape); return p },
		"helper-":     func(raw json.RawMessage) []rules.Problem { _, p := rules.ParseHelper(raw); return p },
	}
	n := 0
	for _, kind := range []string{"valid", "invalid"} {
		files, err := filepath.Glob(filepath.Join("..", "..", "schemas", "examples", kind, "*.json"))
		if err != nil || len(files) == 0 {
			t.Fatalf("no fixtures: %v", err)
		}
		for _, f := range files {
			base := filepath.Base(f)
			var fn func(json.RawMessage) []rules.Problem
			for prefix, p := range parse {
				if strings.HasPrefix(base, prefix) {
					fn = p
				}
			}
			if fn == nil {
				continue // links are checked by the service with the registry
			}
			raw, err := os.ReadFile(f) //nolint:gosec // fixtures in the repository
			if err != nil {
				t.Fatal(err)
			}
			problems := fn(raw)
			if (kind == "valid") != (len(problems) == 0) {
				t.Errorf("%s/%s: problems %+v", kind, base, problems)
			}
			n++
		}
	}
	if n < 15 {
		t.Fatalf("only %d fixtures checked", n)
	}
}
