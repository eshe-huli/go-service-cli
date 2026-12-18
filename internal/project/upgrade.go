package project

import (
	"encoding/json"
	"sort"
	"strings"
)

const legacyVersionV1 = "0.1.0"
const legacySchemaV1 = 1
const legacyPolicyV1 = "go-service/v1"
const legacyVersionV2 = "0.2.0"
const legacySchemaV2 = 2
const legacyPolicyV2 = "go-service/v2"

// releasedV3 are the earlier gsvc releases of the current go-service/v3
// contract. Their manifests are already current; upgrading regenerates the
// files this release renders differently.
var releasedV3 = []string{"0.3.0"}

type legacyManifestV1 struct {
	SchemaVersion int      `json:"schema_version"`
	ToolVersion   string   `json:"tool_version"`
	Policy        string   `json:"policy"`
	Service       string   `json:"service"`
	GoModule      string   `json:"go_module"`
	Modules       []Module `json:"modules"`
}

type versionProbe struct {
	SchemaVersion int    `json:"schema_version"`
	ToolVersion   string `json:"tool_version"`
	Policy        string `json:"policy"`
}

// LoadForUpgrade accepts the current format or one of the explicitly supported
// older formats (gsvc 0.1.0 go-service/v1, gsvc 0.2.0 go-service/v2 and earlier
// go-service/v3 releases). It validates old ownership metadata before returning
// a current manifest for the normal guarded Render -> BuildPlan -> Apply
// workflow. The manifest changes keep every wire contract: v1 and v2 money
// fields become decimal (the same decimal string) and every endpoint gets its
// default permission; a v3 manifest is already current and stays as it is.
func LoadForUpgrade(root string) (Loaded, bool, error) {
	b, ok, err := Read(root, ManifestPath)
	if err != nil {
		return Loaded{}, false, err
	}
	if !ok {
		return Loaded{}, false, Fail("PROJECT001", "gsvc.json is missing", "")
	}
	var probe versionProbe
	if err = json.Unmarshal(b, &probe); err != nil {
		return Loaded{}, false, Fail("CONFIG005", err.Error(), "Fix malformed configuration; defaults are never silently substituted.")
	}
	if probe.SchemaVersion == SchemaVersion && probe.ToolVersion == Version && probe.Policy == Policy {
		loaded, loadErr := Load(root)
		return loaded, true, loadErr
	}
	var manifest Manifest
	carry := true
	switch {
	case probe.SchemaVersion == legacySchemaV1 && probe.ToolVersion == legacyVersionV1 && probe.Policy == legacyPolicyV1:
		var legacy legacyManifestV1
		if err = DecodeStrict(b, &legacy); err != nil {
			return Loaded{}, false, Fail("CONFIG005", err.Error(), "The v0.1 manifest must not contain undeclared fields.")
		}
		manifest = Manifest{Service: legacy.Service, GoModule: legacy.GoModule, Capabilities: []Capability{}, Modules: legacy.Modules}
	case probe.SchemaVersion == legacySchemaV2 && probe.ToolVersion == legacyVersionV2 && probe.Policy == legacyPolicyV2:
		if err = DecodeStrict(b, &manifest); err != nil {
			return Loaded{}, false, Fail("CONFIG005", err.Error(), "The v0.2 manifest must not contain undeclared fields.")
		}
		if manifest.Capabilities == nil {
			return Loaded{}, false, Fail("CAPABILITY001", "capabilities must be an explicit array", "Restore gsvc.json from version control.")
		}
	case probe.SchemaVersion == SchemaVersion && probe.Policy == Policy && contains(releasedV3, probe.ToolVersion):
		if err = DecodeStrict(b, &manifest); err != nil {
			return Loaded{}, false, Fail("CONFIG005", err.Error(), "The v"+probe.ToolVersion+" manifest must not contain undeclared fields.")
		}
		if manifest.Capabilities == nil {
			return Loaded{}, false, Fail("CAPABILITY001", "capabilities must be an explicit array", "Restore gsvc.json from version control.")
		}
		carry = false
	default:
		return Loaded{}, false, Fail("UPGRADE001", "unsupported project contract version", "This CLI upgrades go-service/v1 (gsvc 0.1.0), go-service/v2 (gsvc 0.2.0) and go-service/v3 (gsvc "+strings.Join(releasedV3, ", ")+").")
	}
	manifest.SchemaVersion, manifest.ToolVersion, manifest.Policy = SchemaVersion, Version, Policy
	if carry {
		carryContracts(&manifest)
	}
	Normalize(&manifest)
	if err = Validate(manifest); err != nil {
		return Loaded{}, false, err
	}

	state, err := loadLegacyOwnershipState(root, b, probe.SchemaVersion, probe.ToolVersion)
	if err != nil {
		return Loaded{}, false, err
	}
	return Loaded{Root: root, Manifest: manifest, State: state}, false, nil
}

// carryContracts moves an older manifest onto this schema without changing any
// wire contract: the old money type was a decimal string, which is now decimal,
// and each endpoint names its default permission.
func carryContracts(m *Manifest) {
	for i := range m.Modules {
		mod := &m.Modules[i]
		for j := range mod.Operations {
			op := &mod.Operations[j]
			for _, fields := range [][]Field{op.Input, op.Output} {
				for k := range fields {
					if fields[k].Type == "money" {
						fields[k].Type = "decimal"
					}
				}
			}
			if op.Endpoint != nil && !op.Endpoint.Public && op.Endpoint.Permission == "" {
				op.Endpoint.Permission = DefaultPermission(mod.Name, op.Name)
			}
		}
	}
}

// ReleaseDropped stops tracking developer-owned files this version no longer
// renders, such as the operation test scaffolds of gsvc 0.1 and 0.2. The files
// stay on disk, unchanged and still the developer's.
func ReleaseDropped(state *State, files Files) []string {
	released := []string{}
	for p, o := range state.Files {
		if _, ok := files[p]; !ok && o.Owner == "developer" {
			released = append(released, p)
			delete(state.Files, p)
		}
	}
	sort.Strings(released)
	return released
}

// PinnedVersion is the gsvc version a project's manifest pins.
func PinnedVersion(root string) (string, error) {
	b, ok, err := Read(root, ManifestPath)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", Fail("PROJECT001", "gsvc.json is missing", "")
	}
	var probe versionProbe
	if err = json.Unmarshal(b, &probe); err != nil {
		return "", Fail("CONFIG005", err.Error(), "")
	}
	return probe.ToolVersion, nil
}

// SafeVersion accepts only plain release numbers, such as 0.1.0, as part of a
// binary name.
func SafeVersion(v string) bool {
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return false
	}
	for _, p := range parts {
		if p == "" || len(p) > 4 || strings.Trim(p, "0123456789") != "" {
			return false
		}
	}
	return true
}

func loadLegacyOwnershipState(root string, manifestBytes []byte, schema int, version string) (State, error) {
	stateBytes, ok, err := Read(root, StatePath)
	if err != nil {
		return State{}, err
	}
	if !ok {
		return State{}, Fail("STATE001", "ownership state is missing", "Restore .gsvc/ownership.json from version control.")
	}
	var state State
	if err = DecodeStrict(stateBytes, &state); err != nil {
		return State{}, Fail("STATE001", err.Error(), "")
	}
	if state.SchemaVersion != schema || state.ToolVersion != version || state.ManifestSHA256 != Hash(manifestBytes) {
		return State{}, Fail("STATE002", "v"+version+" manifest or ownership state was edited outside the CLI", "Restore both files from version control before upgrading.")
	}
	if len(state.Files) == 0 {
		return State{}, Fail("STATE003", "ownership state contains no files", "")
	}
	for path, ownership := range state.Files {
		if !validLegacyOwnership(path, ownership) {
			return State{}, Fail("STATE003", "invalid ownership entry: "+path, "")
		}
	}
	return state, nil
}

func validLegacyOwnership(filePath string, ownership Ownership) bool {
	if !ValidRelative(filePath) || filePath == ManifestPath || strings.HasPrefix(filePath, ".gsvc/") {
		return false
	}
	if ownership.Owner != "generated" && ownership.Owner != "developer" {
		return false
	}
	return ownership.Owner != "generated" || len(ownership.SHA256) == 64
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// SameContract reports whether a project pinned to version already has the
// current go-service/v3 manifest, so an upgrade only regenerates files.
func SameContract(version string) bool { return contains(releasedV3, version) }
