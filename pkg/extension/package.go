package extension

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
)

// ModulePackage identifies the compiled release used by an installation.
// The digest covers its manifest and the bytes of both families of migrations.
// Native handler changes require a new package version.
type ModulePackage struct {
	ID      string
	Version string
	Digest  string
}

func (r *Registry) fingerprintPackages() error {
	steps := make(map[string][]ModuleMigration, len(r.migrations))
	for _, plan := range r.migrations {
		steps[plan.ModuleID] = plan.Steps
	}
	for _, m := range r.ordered {
		raw, err := json.Marshal(m)
		if err != nil {
			return err
		}
		hash := sha256.New()
		hash.Write(raw)
		for _, step := range steps[m.ID] {
			hash.Write(step.Digest[:])
		}
		r.packages = append(r.packages, ModulePackage{m.ID, m.Version, hex.EncodeToString(hash.Sum(nil))})
	}
	return nil
}

// Packages returns immutable release identities in dependency order.
func (r *Registry) Packages() []ModulePackage {
	return slices.Clone(r.packages)
}
