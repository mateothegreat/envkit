package main

import (
	"bytes"
	"strings"
	"sync"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func runHelp(t *testing.T, args ...string) string {
	t.Helper()
	var out bytes.Buffer
	cmd := newRootCmd()
	cmd.SetOut(&out)
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs(args)
	if err := cmd.Execute(); err != nil {
		t.Fatalf("execute %v failed: %v", args, err)
	}
	return out.String()
}

func TestHelpPlainWhenNotTTY(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	t.Setenv("FORCE_COLOR", "")
	t.Setenv("CLICOLOR_FORCE", "")

	out := runHelp(t, "--help")
	if strings.Contains(out, "\x1b[") {
		t.Fatalf("expected plain output for non-TTY buffer, got ANSI escapes:\n%q", out)
	}
	for _, want := range []string{
		"Manage your environment like a boss.",
		"Usage:",
		"envkit [flags]",
		"envkit [command]",
		"Commands:",
		"packages",
		"dotfiles",
		"config",
		"Flags:",
		"--config string",
		"(default 10)",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("root help missing %q:\n%s", want, out)
		}
	}
}

func TestHelpColorizedAndAlignmentPreserved(t *testing.T) {
	cases := [][]string{
		{"--help"},
		{"packages", "--help"},
		{"packages", "install", "--help"},
		{"dotfiles", "uninstall", "--help"},
		{"config", "--help"},
	}

	for _, args := range cases {
		t.Run(strings.Join(args, "_"), func(t *testing.T) {
			t.Setenv("NO_COLOR", "")
			t.Setenv("FORCE_COLOR", "")
			t.Setenv("CLICOLOR_FORCE", "")
			plain := runHelp(t, args...)

			t.Setenv("FORCE_COLOR", "1")
			colored := runHelp(t, args...)

			if !strings.Contains(colored, ansiHeading+"Usage:"+ansiReset) {
				t.Errorf("expected colored Usage heading in:\n%q", colored)
			}
			if !strings.Contains(colored, ansiHeading+"Flags:"+ansiReset) {
				t.Errorf("expected colored Flags heading in:\n%q", colored)
			}
			if stripped := ansi.Strip(colored); stripped != plain {
				t.Errorf("stripped colored output differs from plain output.\n--- plain ---\n%s\n--- stripped ---\n%s", plain, stripped)
			}
		})
	}
}

func TestHelpColorSections(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	t.Setenv("FORCE_COLOR", "1")
	t.Setenv("CLICOLOR_FORCE", "")

	rootOut := runHelp(t, "--help")
	for _, want := range []string{
		ansiBold + "Manage your environment like a boss." + ansiReset,
		ansiHeading + "Commands:" + ansiReset,
		ansiCommandName + "packages" + ansiReset,
		ansiUsageCmd + "envkit" + ansiReset + " " + ansiMuted + "[flags]" + ansiReset,
		ansiFlagName + "-c, --config" + ansiReset + " " + ansiFlagType + "string" + ansiReset,
		ansiFlagName + "-d, --debug" + ansiReset + ansiFlagType + "[=true|false]" + ansiReset,
		ansiMuted + "(default 10)" + ansiReset,
	} {
		if !strings.Contains(rootOut, want) {
			t.Errorf("root colored help missing %q", want)
		}
	}

	installOut := runHelp(t, "packages", "install", "--help")
	for _, want := range []string{
		ansiUsageCmd + "envkit packages install" + ansiReset + " " + ansiUsageArg + "[package...]" + ansiReset + " " + ansiMuted + "[flags]" + ansiReset,
		ansiHeading + "Aliases:" + ansiReset,
		ansiAlias + "install" + ansiReset + ", " + ansiAlias + "i" + ansiReset,
		ansiHeading + "Global Flags:" + ansiReset,
	} {
		if !strings.Contains(installOut, want) {
			t.Errorf("packages install colored help missing %q", want)
		}
	}

	uninstallOut := runHelp(t, "dotfiles", "uninstall", "--help")
	for _, want := range []string{
		ansiHeading + "Examples:" + ansiReset,
		ansiExample + "envkit dotfiles uninstall my-dotfiles" + ansiReset,
	} {
		if !strings.Contains(uninstallOut, want) {
			t.Errorf("dotfiles uninstall colored help missing %q", want)
		}
	}
}

func TestHelpNoColorOverridesForceColor(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	t.Setenv("FORCE_COLOR", "1")
	t.Setenv("CLICOLOR_FORCE", "1")

	out := runHelp(t, "--help")
	if strings.Contains(out, "\x1b[") {
		t.Fatalf("expected NO_COLOR to disable ANSI escapes, got:\n%q", out)
	}
}

func TestUsageTemplateColorized(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	t.Setenv("FORCE_COLOR", "1")
	t.Setenv("CLICOLOR_FORCE", "")

	var out bytes.Buffer
	cmd := newRootCmd()
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	if err := cmd.Usage(); err != nil {
		t.Fatalf("Usage failed: %v", err)
	}
	got := out.String()
	if !strings.Contains(got, ansiHeading+"Usage:"+ansiReset) {
		t.Fatalf("expected colored Usage heading in Usage() output, got:\n%q", got)
	}
	if strings.Contains(got, "Manage your environment like a boss.") {
		t.Fatalf("Usage() should omit description, got:\n%s", got)
	}
}

func TestColorizeFlagLineEdgeCases(t *testing.T) {
	cases := []struct {
		name string
		line string
	}{
		{"short_and_long_with_type", "  -c, --config string   config path"},
		{"bool_flag", "  -d, --debug[=true|false]   enable debug"},
		{"long_only", "      --tags strings   filter tags (default [a,b])"},
		{"short_only", "  -x string   short only"},
		{"no_desc", "      --bare"},
		{"continuation", "                        continued description (default 5)"},
		{"empty", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			colored := colorizeFlagLine(tc.line)
			if stripped := ansi.Strip(colored); stripped != tc.line {
				t.Errorf("stripped mismatch: got %q, want %q", stripped, tc.line)
			}
		})
	}
}

func TestHelpConcurrentExecutionRaceSafe(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	t.Setenv("FORCE_COLOR", "1")

	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var out bytes.Buffer
			cmd := newRootCmd()
			cmd.SetOut(&out)
			cmd.SetErr(&bytes.Buffer{})
			cmd.SetArgs([]string{"--help"})
			if err := cmd.Execute(); err != nil {
				t.Errorf("concurrent help failed: %v", err)
			}
		}()
	}
	wg.Wait()
}
