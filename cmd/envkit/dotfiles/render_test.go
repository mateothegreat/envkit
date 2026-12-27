package dotfiles

import (
	"bytes"
	"strings"
	"testing"

	dfpkg "github.com/mateothegreat/envkit/envkit/dotfiles"
)

// A buffer is not a terminal, so output must be plain text with no escape codes.
func TestRenderTablePlainWhenNotTTY(t *testing.T) {
	var buf bytes.Buffer
	rows := []dotfileRow{{
		Name:     "my-dotfiles",
		Target:   "~/.dotfiles",
		Source:   "~/.dotfiles",
		Provider: "git",
		Status:   "drift",
	}}
	if err := renderTable(&buf, rows); err != nil {
		t.Fatalf("renderTable: %v", err)
	}
	out := buf.String()
	if strings.Contains(out, "\x1b[") {
		t.Fatalf("plain output contains ANSI escapes:\n%s", out)
	}
	for _, want := range []string{"NAME", "PROVIDER", "my-dotfiles", "~/.dotfiles", "drift"} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
}

func TestPrinterPlainWhenNotTTY(t *testing.T) {
	var buf bytes.Buffer
	p := newPrinter(&buf)
	p.ok("%s installed", "x")
	p.fail("%s: %v", "x", "boom")
	p.summary("summary: done")
	out := buf.String()
	if strings.Contains(out, "\x1b[") {
		t.Fatalf("plain printer output contains ANSI escapes: %q", out)
	}
	if !strings.Contains(out, "✓ x installed") || !strings.Contains(out, "✗ x: boom") {
		t.Fatalf("markers missing: %q", out)
	}
}

func TestStatusStyleCoversAllStatuses(t *testing.T) {
	for _, s := range []string{"linked", "copied", "unlinked", "drift", "missing", "error", "other"} {
		_ = statusStyle(dfpkg.Status(s))
	}
}
