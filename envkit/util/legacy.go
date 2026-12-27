package util

import (
	"fmt"

	"gopkg.in/yaml.v3"
)

// RenameLegacyKey renames the top-level mapping key oldKey to newKey in doc so
// a manifest written with a retired key still decodes into the current struct.
//
// Purpose: lets packages.yaml files that use the retired `plugins` key keep
// loading after the key became `packages`.
//
// Value: avoids silently dropping every entry (yaml.v3 ignores unknown keys),
// and lets the write helpers that edit the node tree persist the new key the
// next time the file is saved.
//
// Impact: mutates doc in place. Returns an error when both keys are present,
// because the intent is ambiguous. A document that is not a top-level mapping
// is left unchanged with migrated=false.
//
// Arguments:
//   - doc: a document node from yaml.Unmarshal into a yaml.Node.
//   - oldKey: the retired key name.
//   - newKey: the key name to use instead.
//
// Returns true when oldKey was renamed.
//
// Examples:
//
//	migrated, err := RenameLegacyKey(&doc, "plugins", "packages")
func RenameLegacyKey(doc *yaml.Node, oldKey, newKey string) (bool, error) {
	if doc == nil {
		return false, nil
	}
	root := doc
	if root.Kind == yaml.DocumentNode {
		if len(root.Content) == 0 {
			return false, nil
		}
		root = root.Content[0]
	}
	if root.Kind != yaml.MappingNode {
		return false, nil
	}

	oldIdx, newIdx := -1, -1
	for i := 0; i+1 < len(root.Content); i += 2 {
		switch root.Content[i].Value {
		case oldKey:
			oldIdx = i
		case newKey:
			newIdx = i
		}
	}
	if oldIdx < 0 {
		return false, nil
	}
	if newIdx >= 0 {
		return false, fmt.Errorf("both %q and %q are set; remove %q", oldKey, newKey, oldKey)
	}
	root.Content[oldIdx].Value = newKey
	return true, nil
}
