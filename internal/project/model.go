// Package project defines the versioned service contract. Generation and checking
// both consume this model; there is no second, independently configured layout.
package project

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/token"
	"io"
	"net/http"
	"path"
	"regexp"
	"sort"
	"strings"
)

const Version = "0.3.1"
const SchemaVersion = 3
const Policy = "go-service/v3"
const ManifestPath = "gsvc.json"
const StatePath = ".gsvc/ownership.json"

// Error is a stable, machine-readable failure, not a panic or a prompt.
type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Hint    string `json:"hint,omitempty"`
}

func (e *Error) Error() string              { return e.Code + ": " + e.Message }
func Fail(code, message, hint string) error { return &Error{code, message, hint} }

type Manifest struct {
	SchemaVersion int          `json:"schema_version"`
	ToolVersion   string       `json:"tool_version"`
	Policy        string       `json:"policy"`
	Service       string       `json:"service"`
	GoModule      string       `json:"go_module"`
	Capabilities  []Capability `json:"capabilities"`
	Modules       []Module     `json:"modules"`
}
type Capability struct {
	ID      string `json:"id"`
	Version int    `json:"version"`
}
type Module struct {
	Name         string       `json:"name"`
	Vocabularies []Vocabulary `json:"vocabularies,omitempty"`
	Operations   []Operation  `json:"operations"`
}

// Vocabulary is a closed set of values the module's domain owns (TYPE), such as
// a transfer state. Fields name it as their type.
type Vocabulary struct {
	Name   string   `json:"name"`
	Values []string `json:"values"`
}
type Operation struct {
	Name     string    `json:"name"`
	Kind     string    `json:"kind"`
	Input    []Field   `json:"input"`
	Output   []Field   `json:"output"`
	Endpoint *Endpoint `json:"endpoint,omitempty"`
}
type Field struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

// Endpoint binds an operation to HTTP. Every endpoint names the permission its
// caller must hold; Public is an explicit, visible exception for callers that
// cannot carry credentials (health probes, signed provider callbacks).
type Endpoint struct {
	Method     string `json:"method"`
	Path       string `json:"path"`
	Permission string `json:"permission,omitempty"`
	Public     bool   `json:"public,omitempty"`
}
type Ownership struct {
	Owner  string `json:"owner"`
	SHA256 string `json:"sha256,omitempty"`
}
type State struct {
	SchemaVersion  int                  `json:"schema_version"`
	ToolVersion    string               `json:"tool_version"`
	ManifestSHA256 string               `json:"manifest_sha256"`
	Files          map[string]Ownership `json:"files"`
}

var kebab = regexp.MustCompile(`^[a-z][a-z0-9]*(?:-[a-z0-9]+)*$`)
var pkgName = regexp.MustCompile(`^[a-z][a-z0-9]*$`)
var fieldName = regexp.MustCompile(`^[a-z][a-z0-9]*(?:_[a-z0-9]+)*$`)
var modulePath = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._~/-]*$`)
var literalSegment = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
var permissionName = regexp.MustCompile(`^[a-z][a-z0-9]*(?:-[a-z0-9]+)*(?:\.[a-z][a-z0-9]*(?:-[a-z0-9]+)*)+$`)
var vocabularyValue = regexp.MustCompile(`^[a-z][a-z0-9]*(?:[_-][a-z0-9]+)*$`)

// FieldTypes are the built-in field types. A module's vocabularies add more.
var FieldTypes = []string{"string", "decimal", "money", "bool", "int64", "uuid", "timestamp"}

func builtinType(t string) bool {
	for _, b := range FieldTypes {
		if b == t {
			return true
		}
	}
	return false
}

// DefaultPermission is the permission an endpoint gets unless one is named.
func DefaultPermission(module, operation string) string { return module + "." + operation }

func New(name, module string) Manifest {
	return Manifest{SchemaVersion: SchemaVersion, ToolVersion: Version, Policy: Policy, Service: name, GoModule: module, Capabilities: []Capability{}, Modules: []Module{}}
}
func DecodeStrict(data []byte, out any) error {
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(out); err != nil {
		return err
	}
	var extra any
	if err := d.Decode(&extra); err != io.EOF {
		return fmt.Errorf("expected exactly one JSON document")
	}
	return nil
}
func JSON(v any) []byte {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		panic(err)
	}
	return append(b, '\n')
}
func Normalize(m *Manifest) {
	if m.Capabilities == nil {
		m.Capabilities = []Capability{}
	}
	sort.Slice(m.Capabilities, func(i, j int) bool { return m.Capabilities[i].ID < m.Capabilities[j].ID })
	if m.Modules == nil {
		m.Modules = []Module{}
	}
	sort.Slice(m.Modules, func(i, j int) bool { return m.Modules[i].Name < m.Modules[j].Name })
	for i := range m.Modules {
		if m.Modules[i].Operations == nil {
			m.Modules[i].Operations = []Operation{}
		}
		if len(m.Modules[i].Vocabularies) == 0 {
			m.Modules[i].Vocabularies = nil
		}
		sort.Slice(m.Modules[i].Vocabularies, func(a, b int) bool { return m.Modules[i].Vocabularies[a].Name < m.Modules[i].Vocabularies[b].Name })
		sort.Slice(m.Modules[i].Operations, func(a, b int) bool { return m.Modules[i].Operations[a].Name < m.Modules[i].Operations[b].Name })
		for j := range m.Modules[i].Operations {
			op := &m.Modules[i].Operations[j]
			if op.Input == nil {
				op.Input = []Field{}
			}
			if op.Output == nil {
				op.Output = []Field{}
			}
		}
	}
}
func ValidateName(name string) error {
	if !kebab.MatchString(name) {
		return Fail("INPUT001", "name must be lower-kebab-case: "+name, "Example: create-payment")
	}
	return nil
}
func ValidateOperationName(name string) error {
	if err := ValidateName(name); err != nil {
		return err
	}
	if name == "doc" || name == "test" || name == "gen" || strings.HasSuffix(name, "-test") || strings.HasSuffix(name, "-gen") {
		return Fail("INPUT006", "operation name collides with reserved Go file suffixes: "+name, "Do not use doc or names ending in -test or -gen.")
	}
	return nil
}
func ValidateModuleName(name string) error {
	if !pkgName.MatchString(name) || token.Lookup(name).IsKeyword() || name == "init" || name == "main" || name == "internal" || name == "bootstrap" || name == "platform" || name == "vendor" || name == "testdata" || name == "http" || name == "httpx" || name == "access" || name == "logger" || name == "auth" {
		return Fail("INPUT002", "invalid or reserved business module name: "+name, "Use one lowercase Go package name, such as payments.")
	}
	return nil
}
func ValidateGoModule(s string) error {
	if !modulePath.MatchString(s) || !strings.Contains(strings.Split(s, "/")[0], ".") {
		return Fail("INPUT003", "invalid Go module path: "+s, "Example: github.com/your-org/payments-api")
	}
	for _, p := range strings.Split(s, "/") {
		if p == "" || p == "." || p == ".." || strings.HasSuffix(p, ".") {
			return Fail("INPUT003", "invalid Go module path: "+s, "")
		}
	}
	return nil
}
func Validate(m Manifest) (err error) {
	if m.SchemaVersion != SchemaVersion || m.ToolVersion != Version || m.Policy != Policy {
		return Fail("CONFIG001", "unsupported schema, CLI version, or architecture policy", "Use the CLI version pinned in gsvc.json; upgrades are explicit.")
	}
	if err = ValidateName(m.Service); err != nil {
		return err
	}
	if err = ValidateGoModule(m.GoModule); err != nil {
		return err
	}
	if m.Capabilities == nil {
		return Fail("CAPABILITY001", "capabilities must be an explicit array", "Upgrade the project with gsvc upgrade before using this CLI version.")
	}
	capabilities := map[string]bool{}
	for _, capability := range m.Capabilities {
		if capabilities[capability.ID] {
			return Fail("CAPABILITY003", "duplicate capability: "+capability.ID, "")
		}
		if err = ValidateCapability(capability); err != nil {
			return err
		}
		capabilities[capability.ID] = true
	}
	if err = ValidateCapabilityDependencies(m.Capabilities); err != nil {
		return err
	}
	seen := map[string]bool{}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(http.ResponseWriter, *http.Request) {})
	defer func() {
		if r := recover(); r != nil {
			err = Fail("ROUTE001", fmt.Sprint(r), "Choose a non-conflicting endpoint path.")
		}
	}()
	for _, mod := range m.Modules {
		if err = ValidateModuleName(mod.Name); err != nil {
			return err
		}
		if seen[mod.Name] {
			return Fail("CONFIG002", "duplicate module: "+mod.Name, "")
		}
		seen[mod.Name] = true
		if err = ValidateVocabularies(mod.Vocabularies); err != nil {
			return err
		}
		names := map[string]bool{}
		for _, op := range mod.Operations {
			if err = ValidateOperationName(op.Name); err != nil {
				return err
			}
			if names[Export(op.Name)] {
				return Fail("CONFIG003", "duplicate operation or Go name collision: "+op.Name, "")
			}
			names[Export(op.Name)] = true
			if op.Kind != "command" && op.Kind != "query" {
				return Fail("CONFIG004", "operation kind must be command or query", "")
			}
			if err = ValidateFields(op.Input, mod.Vocabularies); err != nil {
				return err
			}
			if err = ValidateFields(op.Output, mod.Vocabularies); err != nil {
				return err
			}
			if op.Kind == "query" {
				for _, f := range op.Input {
					if f.Type == "money" {
						return Fail("INPUT005", "query input "+f.Name+" cannot be money", "Money travels as a JSON object; use a command, or query by amount:decimal and currency:string.")
					}
				}
			}
			if op.Endpoint != nil {
				want := "POST"
				if op.Kind == "query" {
					want = "GET"
				}
				if op.Endpoint.Method != want {
					return Fail("ROUTE002", op.Kind+" endpoints use "+want, "This profile supports POST commands and GET queries only.")
				}
				if err = ValidateRoute(op); err != nil {
					return err
				}
				if err = ValidateAccess(*op.Endpoint); err != nil {
					return err
				}
				mux.HandleFunc(op.Endpoint.Method+" "+op.Endpoint.Path, func(http.ResponseWriter, *http.Request) {})
			}
		}
	}
	return nil
}

// ValidateAccess requires exactly one of a permission or an explicit public mark.
func ValidateAccess(e Endpoint) error {
	if e.Public {
		if e.Permission != "" {
			return Fail("AUTH002", "a public endpoint cannot also name a permission", "Choose --public or --permission.")
		}
		return nil
	}
	if !permissionName.MatchString(e.Permission) {
		return Fail("AUTH001", "endpoint permission must look like module.action: "+e.Permission, "Example: payments.submit-transfer. Every endpoint names the permission its caller must hold.")
	}
	return nil
}

// ValidateVocabularies checks a module's closed value sets.
func ValidateVocabularies(vocabularies []Vocabulary) error {
	types := map[string]bool{}
	for _, v := range vocabularies {
		if err := ValidateName(v.Name); err != nil {
			return err
		}
		if builtinType(v.Name) || types[Export(v.Name)] {
			return Fail("VOCAB001", "vocabulary name is a built-in type or a duplicate: "+v.Name, "")
		}
		types[Export(v.Name)] = true
		if len(v.Values) == 0 {
			return Fail("VOCAB002", "vocabulary has no values: "+v.Name, "")
		}
		values := map[string]bool{}
		for _, value := range v.Values {
			if !vocabularyValue.MatchString(value) {
				return Fail("VOCAB002", "vocabulary values must be lowercase words joined by _ or -: "+value, "Example: in_review")
			}
			if values[Export(value)] {
				return Fail("VOCAB002", "duplicate vocabulary value: "+value, "")
			}
			values[Export(value)] = true
		}
	}
	return nil
}

// FindVocabulary is the module vocabulary named t, if any.
func FindVocabulary(vocabularies []Vocabulary, t string) (Vocabulary, bool) {
	for _, v := range vocabularies {
		if v.Name == t {
			return v, true
		}
	}
	return Vocabulary{}, false
}

func ValidateFields(fields []Field, vocabularies []Vocabulary) error {
	seen := map[string]bool{}
	for _, f := range fields {
		if !fieldName.MatchString(f.Name) {
			return Fail("INPUT004", "field names must be snake_case: "+f.Name, "")
		}
		goName := Export(f.Name)
		if goName == "Validate" || seen[goName] {
			return Fail("INPUT004", "duplicate or reserved field name: "+f.Name, "")
		}
		seen[goName] = true
		if _, vocabulary := FindVocabulary(vocabularies, f.Type); !builtinType(f.Type) && !vocabulary {
			return Fail("INPUT005", "unsupported field type: "+f.Type, "Supported types: "+strings.Join(FieldTypes, ", ")+", or a vocabulary of the module (gsvc add vocabulary).")
		}
	}
	return nil
}
func ParseFields(s string, vocabularies []Vocabulary) ([]Field, error) {
	fields := []Field{}
	if strings.TrimSpace(s) == "" {
		return fields, nil
	}
	for _, spec := range strings.Split(s, ",") {
		parts := strings.Split(strings.TrimSpace(spec), ":")
		if len(parts) != 2 {
			return nil, Fail("INPUT004", "invalid field: "+spec, "Use name:type,name:type.")
		}
		fields = append(fields, Field{parts[0], parts[1]})
	}
	return fields, ValidateFields(fields, vocabularies)
}
func ValidateRoute(op Operation) error {
	p := op.Endpoint.Path
	if p == "/healthz" {
		return Fail("ROUTE003", "the /healthz path is reserved", "")
	}
	if !strings.HasPrefix(p, "/") || p == "/" || strings.HasSuffix(p, "/") || path.Clean(p) != p {
		return Fail("ROUTE003", "endpoint must be a clean absolute path without a trailing slash: "+p, "")
	}
	inputs := map[string]Field{}
	for _, f := range op.Input {
		inputs[f.Name] = f
	}
	vars := map[string]bool{}
	for _, s := range strings.Split(p[1:], "/") {
		if strings.HasPrefix(s, "{") && strings.HasSuffix(s, "}") {
			n := strings.TrimSuffix(strings.TrimPrefix(s, "{"), "}")
			f, ok := inputs[n]
			if op.Kind != "query" || !ok || (f.Type != "string" && f.Type != "uuid") || vars[n] {
				return Fail("ROUTE004", "path variables require unique string or uuid inputs on a query: "+s, "")
			}
			vars[n] = true
		} else if !literalSegment.MatchString(s) {
			return Fail("ROUTE003", "unsupported route segment: "+s, "Use literal segments and query string variables like /payments/{id}.")
		}
	}
	return nil
}
func Export(s string) string {
	var b strings.Builder
	for _, p := range strings.FieldsFunc(s, func(r rune) bool { return r == '-' || r == '_' }) {
		switch p {
		case "id", "api", "http", "url", "uuid", "json", "sql":
			b.WriteString(strings.ToUpper(p))
		default:
			b.WriteString(strings.ToUpper(p[:1]))
			b.WriteString(p[1:])
		}
	}
	return b.String()
}
func Stem(s string) string { return strings.ReplaceAll(s, "-", "_") }

// GoType is the application type of a built-in field type. Vocabulary types
// are domain types, named by the generator.
func GoType(t string) string {
	switch t {
	case "decimal":
		return "string"
	case "money":
		return "gsvcmoney.Money"
	case "uuid":
		return "gsvcid.UUID"
	case "timestamp":
		return "time.Time"
	}
	return t
}
func (m *Manifest) FindModule(name string) *Module {
	for i := range m.Modules {
		if m.Modules[i].Name == name {
			return &m.Modules[i]
		}
	}
	return nil
}
func (m *Module) FindOperation(name string) *Operation {
	for i := range m.Operations {
		if m.Operations[i].Name == name {
			return &m.Operations[i]
		}
	}
	return nil
}
