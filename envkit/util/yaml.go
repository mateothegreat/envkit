package util

import (
	"bytes"
	"os"

	"gopkg.in/yaml.v3"
)

// WriteYAML encodes doc with 2-space indentation, re-prepends "---\n" if file
// originally had one (yaml.v3 drops document start markers on encode), and
// overwrites file with mode 0644.
func WriteYAML(file string, doc *yaml.Node) error {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(doc); err != nil {
		return err
	}
	if err := enc.Close(); err != nil {
		return err
	}
	// yaml.v3 drops the leading "---" marker; keep it if the file had one.
	out := buf.Bytes()
	if orig, err := os.ReadFile(file); err == nil && bytes.HasPrefix(orig, []byte("---\n")) {
		out = append([]byte("---\n"), out...)
	}
	return os.WriteFile(file, out, 0o644)
}
