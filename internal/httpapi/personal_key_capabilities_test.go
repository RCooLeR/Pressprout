package httpapi

import (
	"slices"

	"github.com/RCooLeR/Pressprout/internal/machineops"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// keyCapabilities names the capabilities a personal key needs to run
// operations: each operation's capability, with content for draft reading.
func keyCapabilities(operations []string) []string {
	held := map[string]bool{}
	read := false
	for _, id := range operations {
		definition, ok := machineops.Lookup(id)
		if !ok {
			panic("unknown operation " + id)
		}
		switch {
		case id == "getMediaTexts" || id == "listMediaSelections" || id == "mediaSelectionSummaries":
			held["media"] = true
		case definition.Capability == "content.read_draft":
			read = true
		default:
			held[definition.Capability] = true
		}
	}
	if read && !held["content"] && !held["seo"] && !held["publish"] {
		held["content"] = true
	}
	return slices.DeleteFunc(storage.CapabilityNames(), func(name string) bool { return !held[name] })
}
