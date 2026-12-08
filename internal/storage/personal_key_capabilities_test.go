package storage

import "github.com/RCooLeR/Pressprout/internal/machineops"

// keyCapabilities names the capabilities a personal key needs to run
// operations: each operation's capability, with content for draft reading.
func keyCapabilities(operations []string) []string {
	var bits RoleCapabilities
	read := false
	for _, id := range operations {
		definition, ok := machineops.Lookup(id)
		if !ok {
			panic("unknown operation " + id)
		}
		switch {
		case mediaSelectionOperations[id]:
			bits |= capMedia
		case definition.Capability == "content.read_draft":
			read = true
		default:
			bits |= RoleCapabilities(0).with(definition.Capability)
		}
	}
	if read && bits&draftReaders == 0 {
		bits |= capContent
	}
	return capabilityNames(bits)
}

func (bits RoleCapabilities) with(name string) RoleCapabilities {
	for _, c := range roleCapabilities {
		if c.name == name {
			return bits | c.bit
		}
	}
	panic("unknown capability " + name)
}
