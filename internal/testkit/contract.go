package testkit

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"

	"github.com/dlclark/regexp2"
	"github.com/santhosh-tekuri/jsonschema/v6"
	"gopkg.in/yaml.v3"
)

// Contract validates responses against api/openapi.yaml (CT-4).
type Contract struct {
	url   string
	spec  map[string]any
	paths []specPath

	mu       sync.Mutex
	compiler *jsonschema.Compiler
	cache    map[string]*jsonschema.Schema
}

type specPath struct {
	template string
	re       *regexp.Regexp
}

var (
	contractOnce sync.Once
	contract     *Contract
	contractErr  error
)

// LoadContract parses api/openapi.yaml once per test binary.
func LoadContract() (*Contract, error) {
	contractOnce.Do(func() { contract, contractErr = loadContract() })
	return contract, contractErr
}

func repoRoot() string {
	_, file, _, _ := runtime.Caller(0)
	return filepath.Join(filepath.Dir(file), "..", "..")
}

func loadContract() (*Contract, error) {
	file := filepath.Join(repoRoot(), "api", "openapi.yaml")
	raw, err := os.ReadFile(file) //nolint:gosec // a fixed path in the repository
	if err != nil {
		return nil, err
	}
	var y any
	if err := yaml.Unmarshal(raw, &y); err != nil {
		return nil, err
	}
	js, err := json.Marshal(y)
	if err != nil {
		return nil, err
	}
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(js))
	if err != nil {
		return nil, err
	}
	abs, err := filepath.Abs(file)
	if err != nil {
		return nil, err
	}
	c := &Contract{url: "file://" + filepath.ToSlash(abs), spec: doc.(map[string]any), cache: map[string]*jsonschema.Schema{}}
	c.compiler = jsonschema.NewCompiler()
	c.compiler.DefaultDraft(jsonschema.Draft2020)
	// The specs use ECMAScript patterns (lookahead), which Go's regexp lacks.
	c.compiler.UseRegexpEngine(ecmaRegexp)
	// The schemas refer to each other by their $id; load those from schemas/.
	c.compiler.UseLoader(jsonschema.SchemeURLLoader{"file": jsonschema.FileLoader{}, "https": schemaLoader{dir: filepath.Join(repoRoot(), "schemas")}})
	if err := c.compiler.AddResource(c.url, doc); err != nil {
		return nil, err
	}
	for p := range c.spec["paths"].(map[string]any) {
		re := regexp.MustCompile(`\\{[a-z_]+\\}`).ReplaceAllString(regexp.QuoteMeta(p), `[^/]+`)
		c.paths = append(c.paths, specPath{template: p, re: regexp.MustCompile("^" + re + "$")})
	}
	return c, nil
}

// Validate checks a response to method path (as sent, e.g.
// /api/v1/entities/light.x) against the spec. Paths outside the spec (the
// UI) are skipped.
func (c *Contract) Validate(method, path string, status int, contentType string, body []byte) error {
	path, _, _ = strings.Cut(path, "?")
	p := strings.TrimPrefix(path, "/api/v1")
	var tmpl string
	for _, sp := range c.paths {
		if sp.re.MatchString(p) && (tmpl == "" || strings.Count(sp.template, "{") < strings.Count(tmpl, "{")) {
			tmpl = sp.template
		}
	}
	if tmpl == "" {
		return nil
	}
	op, ok := c.spec["paths"].(map[string]any)[tmpl].(map[string]any)[strings.ToLower(method)].(map[string]any)
	if !ok {
		return fmt.Errorf("CT-4: %s %s is not in the spec", method, tmpl)
	}
	responses := op["responses"].(map[string]any)
	key := strconv.Itoa(status)
	resp, ok := responses[key].(map[string]any)
	if !ok {
		return fmt.Errorf("CT-4: %s %s: status %d is not documented", method, tmpl, status)
	}
	pointer := "/paths/" + escape(tmpl) + "/" + strings.ToLower(method) + "/responses/" + key
	if ref, ok := resp["$ref"].(string); ok {
		pointer = strings.TrimPrefix(ref, "#")
		resp = c.lookup(pointer).(map[string]any)
	}
	content, _ := resp["content"].(map[string]any)
	if len(content) == 0 {
		if len(bytes.TrimSpace(body)) > 0 {
			return fmt.Errorf("CT-4: %s %s %d: body not documented", method, tmpl, status)
		}
		return nil
	}
	mt, _, _ := strings.Cut(contentType, ";")
	if _, ok := content[mt]; !ok {
		return fmt.Errorf("CT-4: %s %s %d: content type %q not documented", method, tmpl, status, mt)
	}
	if !strings.HasSuffix(mt, "json") {
		return nil // a file, such as the CA certificate
	}
	sch, err := c.schema(c.url + "#" + pointer + "/content/" + escape(mt) + "/schema")
	if err != nil {
		return err
	}
	inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("CT-4: %s %s %d: %w", method, tmpl, status, err)
	}
	if err := sch.Validate(inst); err != nil {
		return fmt.Errorf("CT-4: %s %s %d: %w", method, tmpl, status, err)
	}
	return nil
}

// Schema validates v against a schema in the spec, e.g.
// "#/components/schemas/Entity".
func (c *Contract) Schema(ref string, body []byte) error {
	sch, err := c.schema(c.url + ref)
	if err != nil {
		return err
	}
	inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(body))
	if err != nil {
		return err
	}
	return sch.Validate(inst)
}

func (c *Contract) schema(loc string) (*jsonschema.Schema, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if s, ok := c.cache[loc]; ok {
		return s, nil
	}
	s, err := c.compiler.Compile(loc)
	if err != nil {
		return nil, fmt.Errorf("CT-4: compile %s: %w", loc, err)
	}
	c.cache[loc] = s
	return s, nil
}

func (c *Contract) lookup(pointer string) any {
	var v any = c.spec
	for _, part := range strings.Split(strings.TrimPrefix(pointer, "/"), "/") {
		part = strings.ReplaceAll(strings.ReplaceAll(part, "~1", "/"), "~0", "~")
		v = v.(map[string]any)[part]
	}
	return v
}

func escape(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "~", "~0"), "/", "~1")
}

var (
	codesOnce sync.Once
	codes     map[string]bool
	codesErr  error
)

// CheckErrorCode fails unless a problem body's code is listed in
// docs/contracts.md §2.5 (CT-6).
func CheckErrorCode(contentType string, body []byte) error {
	if !strings.HasPrefix(contentType, "application/problem+json") {
		return nil
	}
	codesOnce.Do(func() {
		raw, err := os.ReadFile(filepath.Join(repoRoot(), "docs", "contracts.md"))
		if err != nil {
			codesErr = err
			return
		}
		doc := string(raw)
		start := strings.Index(doc, "### 2.5 Errors")
		end := strings.Index(doc[start+1:], "\n### ")
		codes = map[string]bool{}
		for _, m := range regexp.MustCompile("(?m)^[|] `([a-z_]+)` [|] [0-9]{3} [|]").FindAllStringSubmatch(doc[start:start+1+end], -1) {
			codes[m[1]] = true
		}
	})
	if codesErr != nil {
		return codesErr
	}
	var p struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(body, &p); err != nil {
		return fmt.Errorf("CT-6: problem body: %w", err)
	}
	if !codes[p.Code] {
		return fmt.Errorf("CT-6: error code %q is not listed in docs/contracts.md §2.5", p.Code)
	}
	return nil
}

type ecma struct{ re *regexp2.Regexp }

func (e ecma) MatchString(s string) bool {
	ok, err := e.re.MatchString(s)
	return err == nil && ok
}

func (e ecma) String() string { return e.re.String() }

func ecmaRegexp(s string) (jsonschema.Regexp, error) {
	re, err := regexp2.Compile(s, regexp2.ECMAScript)
	if err != nil {
		return nil, err
	}
	return ecma{re}, nil
}

// schemaIDPrefix is the base of the $id of every schema in schemas/.
const schemaIDPrefix = "https://thin-ha.invalid/schemas/"

// schemaLoader loads https://thin-ha.invalid/schemas/X from schemas/X.
type schemaLoader struct{ dir string }

func (l schemaLoader) Load(url string) (any, error) {
	name, ok := strings.CutPrefix(url, schemaIDPrefix)
	if !ok || strings.ContainsAny(name, `/\`) {
		return nil, fmt.Errorf("CT-4: no schema at %s", url)
	}
	return jsonschema.FileLoader{}.Load("file://" + filepath.ToSlash(filepath.Join(l.dir, name)))
}
