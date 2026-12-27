package dotfiles

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeYAML(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "dotfiles.yaml")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestBuildProfileReportStatesAndStats(t *testing.T) {
	repo := t.TempDir()
	home := t.TempDir()

	// installed: source exists and target exists
	if err := os.WriteFile(filepath.Join(repo, "a.conf"), []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "a.conf"), []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	// pending: source exists, target does not
	if err := os.WriteFile(filepath.Join(repo, "b.conf"), []byte("b"), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := &Config{Dotfiles: []*Dotfile{{
		Name:   "repo",
		Target: repo,
		Profiles: map[string]*Profile{
			"prod": {Rules: []*Rule{
				{
					Source:   "b.conf",
					Target:   filepath.Join(home, "b.conf"),
					Link:     true,
					Commands: []string{"echo b"},
				},
			}},
			"dev": {Rules: []*Rule{
				{
					Source:   "a.conf",
					Target:   filepath.Join(home, "a.conf"),
					Backup:   true,
					Commands: []string{"echo a", "echo a2"},
				},
				{Source: "missing.conf", Target: filepath.Join(home, "missing.conf")},
			}},
		},
	}, {
		Name:   "plain",
		Target: repo,
	}}}

	report, err := BuildProfileReport(cfg, "", ProfileFilter{})
	if err != nil {
		t.Fatal(err)
	}

	if got := strings.Join(report.Names, ","); got != "dev,prod" {
		t.Fatalf("names = %q, want dev,prod", got)
	}
	if len(report.Entries) != 2 || report.Entries[0].Name != "dev" ||
		report.Entries[1].Name != "prod" {
		t.Fatalf("entries not in sorted profile order: %+v", report.Entries)
	}

	s := report.Stats
	want := ProfileStats{
		Dotfiles:             2,
		DotfilesWithProfiles: 1,
		Profiles:             2,
		ProfileInstances:     2,
		Rules:                3,
		Link:                 1,
		Copy:                 2,
		Backup:               1,
		Commands:             3,
		Installed:            1,
		Pending:              1,
		Missing:              1,
	}
	if s != want {
		t.Fatalf("stats = %+v\nwant    %+v", s, want)
	}

	dev := report.Entries[0].Rules
	if dev[0].State != RuleStateInstalled || dev[1].State != RuleStateMissing {
		t.Fatalf("dev states = %q, %q", dev[0].State, dev[1].State)
	}
	if report.Entries[1].Rules[0].State != RuleStatePending {
		t.Fatalf("prod state = %q, want pending", report.Entries[1].Rules[0].State)
	}
}

func TestBuildProfileReportFilters(t *testing.T) {
	cfg := &Config{Dotfiles: []*Dotfile{
		{Name: "one", Target: t.TempDir(), Profiles: map[string]*Profile{
			"dev":  {Rules: []*Rule{{Source: "x", Target: "/tmp/x"}}},
			"prod": {Rules: []*Rule{{Source: "y", Target: "/tmp/y"}}},
		}},
		{Name: "two", Target: t.TempDir(), Profiles: map[string]*Profile{
			"dev": {Rules: []*Rule{{Source: "z", Target: "/tmp/z"}}},
		}},
	}}

	report, err := BuildProfileReport(cfg, "", ProfileFilter{Profiles: []string{"dev"}})
	if err != nil {
		t.Fatal(err)
	}
	if report.Stats.Dotfiles != 2 || report.Stats.ProfileInstances != 2 || report.Stats.Rules != 2 {
		t.Fatalf("profile filter stats = %+v", report.Stats)
	}

	report, err = BuildProfileReport(cfg, "", ProfileFilter{Dotfiles: []string{"two"}})
	if err != nil {
		t.Fatal(err)
	}
	if report.Stats.Dotfiles != 1 || len(report.Entries) != 1 ||
		report.Entries[0].Dotfile.Name != "two" {
		t.Fatalf("dotfile filter report = %+v", report.Stats)
	}
}

func TestBuildProfileReportWarnings(t *testing.T) {
	path := writeYAML(t, `dotfiles:
  - name: repo
    target: /tmp/repo
    profiles:
      dev:
        rules:
          - source: a
            target: /tmp/a
            owner: root
            perms: 0755
      empty: {}
`)
	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}

	report, err := BuildProfileReport(cfg, path, ProfileFilter{})
	if err != nil {
		t.Fatal(err)
	}

	joined := strings.Join(report.Warnings, "\n")
	for _, want := range []string{
		`repo[dev] rule[0] line 9: unknown key "owner" is ignored`,
		`repo[dev] rule[0] line 10: unknown key "perms" is ignored`,
		"repo[empty]: profile has no rules",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("warnings missing %q:\n%s", want, joined)
		}
	}
	if report.Stats.EmptyProfiles != 1 {
		t.Errorf("EmptyProfiles = %d, want 1", report.Stats.EmptyProfiles)
	}
}

func TestFindUnknownKeysProfileLevel(t *testing.T) {
	path := writeYAML(t, `dotfiles:
  - name: repo
    profiles:
      dev:
        description: nope
        rules: []
`)
	unknown, err := findUnknownKeys(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(unknown) != 1 || unknown[0].Rule != -1 || unknown[0].Key != "description" {
		t.Fatalf("unknown = %+v", unknown)
	}
}

func TestRuleModeYAMLForms(t *testing.T) {
	for _, tc := range []struct {
		value string
		want  Mode
	}{
		{"0755", 0o755},
		{`"0755"`, 0o755},
		{"755", 0o755},
		{"0o700", 0o700},
		{"0", 0},
		{"0777", 0o777},
	} {
		path := writeYAML(
			t,
			"dotfiles:\n  - name: repo\n    source: /tmp\n    target: /tmp\n    profiles:\n      dev:\n        rules:\n          - source: a\n            target: b\n            mode: "+tc.value+"\n",
		)
		cfg, err := LoadConfig(path)
		if err != nil {
			t.Fatalf("mode %s: %v", tc.value, err)
		}
		if got := cfg.Dotfiles[0].Profiles["dev"].Rules[0].Mode; got != tc.want {
			t.Errorf("mode %s = %s, want %s", tc.value, got, tc.want)
		}
	}
}

func TestRuleModeRejectedInvalid(t *testing.T) {
	for _, value := range []string{"0800", `"abc"`, "01000", "[1]"} {
		path := writeYAML(
			t,
			"dotfiles:\n  - name: repo\n    source: /tmp\n    target: /tmp\n    profiles:\n      dev:\n        rules:\n          - source: a\n            target: b\n            mode: "+value+"\n",
		)
		if _, err := LoadConfig(path); err == nil {
			t.Errorf("mode %s: expected load error", value)
		}
	}
}

func TestBuildProfileReportWarnsModeOnLink(t *testing.T) {
	cfg := &Config{Dotfiles: []*Dotfile{{
		Name: "repo", Source: "/tmp", Target: "/tmp",
		Profiles: map[string]*Profile{"dev": {Rules: []*Rule{
			{Source: "a", Target: "/tmp/a", Type: "link", Mode: 0o755},
		}}},
	}}}
	report, err := BuildProfileReport(cfg, "", ProfileFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(report.Warnings, "\n"), "mode 0755 is ignored for link rules") {
		t.Fatalf("missing link mode warning: %v", report.Warnings)
	}
}
