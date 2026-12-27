package dotfiles

import (
	"bytes"
	"context"
	"regexp"
	"strings"
	"testing"
	"time"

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

func TestPrinterWithTimestampsPrefixesEveryLine(t *testing.T) {
	var buf bytes.Buffer
	p := newPrinter(&buf).withTimestamps()
	p.now = func() time.Time { return time.Date(2026, 12, 27, 8, 28, 5, 0, time.UTC) }
	p.note("watching %s", "x")
	p.ok("%s re-installed", "x")

	want := "2026-12-27 08:28:05 watching x\n2026-12-27 08:28:05 ✓ x re-installed\n"
	if got := buf.String(); got != want {
		t.Fatalf("output = %q, want %q", got, want)
	}
}

// The timestamp is dark gray when color is on, and the message keeps its own
// color.
func TestPrinterTimestampIsDarkGray(t *testing.T) {
	var buf bytes.Buffer
	p := printer{w: &buf, color: true}.withTimestamps()
	p.now = func() time.Time { return time.Date(2026, 12, 27, 8, 28, 5, 0, time.UTC) }

	stamp := p.style(styleTime).Render("2026-12-27 08:28:05")
	p.ok("done")
	if want := stamp + " " + p.style(styleOK).Render("✓ done") + "\n"; buf.String() != want {
		t.Fatalf("output = %q, want %q", buf.String(), want)
	}
	if got := styleTime.GetForeground(); got != styleBorder.GetForeground() {
		t.Fatalf("timestamp color = %v, want the dark gray %v", got, styleBorder.GetForeground())
	}
}

func TestPrinterWithoutTimestampsIsUnchanged(t *testing.T) {
	var buf bytes.Buffer
	p := newPrinter(&buf)
	_ = p.withTimestamps() // must not change p itself
	p.note("plain")
	if got := buf.String(); got != "plain\n" {
		t.Fatalf("output = %q, want no timestamp", got)
	}
}

// Watch mode stamps its messages.
func TestWatchProfileMessagesCarryTimestamp(t *testing.T) {
	d := &dfpkg.Dotfile{
		Name:   "repo",
		Source: t.TempDir(),
		Target: "/unused",
		Profiles: map[string]*dfpkg.Profile{
			"dev": {Rules: []*dfpkg.Rule{{Source: "missing", Target: "/unused/x"}}},
		},
	}
	var buf bytes.Buffer
	watched := profileWatchRules([]*dfpkg.Dotfile{d}, "dev", nil, true)
	_ = watchProfile(context.Background(), newPrinter(&buf), dfpkg.NewManager(false, false), "dev", watched, time.Millisecond)

	line := regexp.MustCompile(`^\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2} ⚠ cannot watch `)
	if !line.MatchString(buf.String()) {
		t.Fatalf("watch message has no timestamp prefix:\n%s", buf.String())
	}
}
