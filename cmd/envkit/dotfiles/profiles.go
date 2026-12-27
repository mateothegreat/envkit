// File profiles.go implements the `envkit dotfiles profiles` subcommand.
package dotfiles

import (
	"fmt"
	"io"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/lipgloss/table"
	dfpkg "github.com/mateothegreat/envkit/envkit/dotfiles"
	"github.com/spf13/cobra"
)

// Palette for the profiles report. Red is reserved for missing sources and
// errors; green marks installed rules and yellow marks pending work.
var (
	profTitle    = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("39"))
	profMuted    = lipgloss.NewStyle().Foreground(lipgloss.Color("245"))
	profHeading  = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("213"))
	profProfile  = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("81"))
	profValue    = lipgloss.NewStyle().Bold(true)
	profCount    = lipgloss.NewStyle().Foreground(lipgloss.Color("37"))
	profLink     = lipgloss.NewStyle().Foreground(lipgloss.Color("39"))
	profCopy     = lipgloss.NewStyle().Foreground(lipgloss.Color("177"))
	profInstall  = lipgloss.NewStyle().Foreground(lipgloss.Color("42"))
	profPending  = lipgloss.NewStyle().Foreground(lipgloss.Color("214"))
	profMissing  = lipgloss.NewStyle().Foreground(lipgloss.Color("196"))
	profWarn     = lipgloss.NewStyle().Foreground(lipgloss.Color("214"))
	profTableHdr = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("245")).Padding(0, 1)
	profCell     = lipgloss.NewStyle().Padding(0, 1)
)

func newProfilesCmd(opts *Options) *cobra.Command {
	var profileNames []string

	cmd := &cobra.Command{
		Use:   "profiles [dotfile...]",
		Short: "Show profiles, their rules, and statistics from dotfiles.yaml",
		Long: `Show every profile declared in dotfiles.yaml with its rules, followed by
summary statistics.

Each rule shows its source, target, mode (link or copy), command count, and
state on disk:

  installed  the source exists and the target already exists
  pending    the source exists and the target does not yet exist
  missing    the source does not exist (for example, a git repo is not cloned)

Warnings flag problems such as profiles without rules and keys that are ignored
because they are not recognized (for example "type" or "mode" on a rule).

Positional arguments restrict the output to the named dotfiles, and --profile
restricts it to the named profiles. Colors are disabled when output is not a
terminal.`,
		Example: `  envkit dotfiles profiles
  envkit dotfiles profiles my-dotfiles
  envkit dotfiles profiles --profile dev`,
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg := opts.Config
			if cfg == nil {
				// Surface the real load error (missing file or invalid YAML).
				loaded, err := dfpkg.LoadConfig(opts.File)
				if err != nil {
					return err
				}
				cfg = loaded
			}

			report, err := dfpkg.BuildProfileReport(cfg, opts.File, dfpkg.ProfileFilter{
				Dotfiles: args,
				Profiles: profileNames,
			})
			if err != nil {
				return err
			}

			return renderProfiles(cmd.OutOrStdout(), opts.File, report)
		},
	}

	cmd.Flags().StringSliceVar(&profileNames, "profile", nil, "only show these profile names (comma-separated or repeated)")

	return cmd
}

// renderProfiles writes the header, summary, per-profile rule tables, and
// warnings for report to w.
func renderProfiles(w io.Writer, configPath string, report *dfpkg.ProfileReport) error {
	var b strings.Builder

	b.WriteString(profTitle.Render("envkit dotfiles profiles"))
	b.WriteString("\n")
	b.WriteString(profMuted.Render("config  ") + configPath + "\n\n")

	writeSummary(&b, report)

	if len(report.Entries) == 0 {
		b.WriteString(profMuted.Render("No profiles found in the selected dotfiles.") + "\n")
	}

	var current *dfpkg.Dotfile
	for _, e := range report.Entries {
		if e.Dotfile != current {
			current = e.Dotfile
			writeDotfileHeader(&b, e.Dotfile)
		}
		writeProfileEntry(&b, e)
	}

	if len(report.Warnings) > 0 {
		writeWarnings(&b, report.Warnings)
	}

	_, err := io.WriteString(w, b.String())
	return err
}

// writeSummary writes the statistics block shown above the profile listing.
func writeSummary(b *strings.Builder, report *dfpkg.ProfileReport) {
	s := report.Stats

	b.WriteString(profHeading.Render("Summary") + "\n")
	writeStat(b, "Dotfiles", fmt.Sprintf("%s  %s", count(s.Dotfiles), profMuted.Render(fmt.Sprintf("(%d with profiles)", s.DotfilesWithProfiles))))

	names := "none"
	if len(report.Names) > 0 {
		names = strings.Join(report.Names, ", ")
	}
	writeStat(b, "Profiles", fmt.Sprintf("%s  %s", count(s.Profiles), profMuted.Render("("+names+")")))
	writeStat(b, "Instances", fmt.Sprintf("%s  %s", count(s.ProfileInstances), profMuted.Render(fmt.Sprintf("(%d empty)", s.EmptyProfiles))))

	writeStat(b, "Rules", fmt.Sprintf("%s  %s  %s  %s",
		count(s.Rules),
		profLink.Render(fmt.Sprintf("link %d", s.Link)),
		profCopy.Render(fmt.Sprintf("copy %d", s.Copy)),
		profMuted.Render(fmt.Sprintf("backup %d", s.Backup)),
	))
	writeStat(b, "Commands", count(s.Commands))
	writeStat(b, "State", fmt.Sprintf("%s  %s  %s",
		profInstall.Render(fmt.Sprintf("%d installed", s.Installed)),
		profPending.Render(fmt.Sprintf("%d pending", s.Pending)),
		missingStat(s.Missing),
	))
	if len(report.Warnings) > 0 {
		writeStat(b, "Warnings", profWarn.Render(fmt.Sprint(len(report.Warnings))))
	}
	b.WriteString("\n")
}

// writeStat writes one aligned label/value row of the summary block.
func writeStat(b *strings.Builder, label, value string) {
	b.WriteString("  " + profMuted.Render(fmt.Sprintf("%-12s", label)) + " " + value + "\n")
}

// writeDotfileHeader writes the heading for a dotfile that has profile entries.
func writeDotfileHeader(b *strings.Builder, d *dfpkg.Dotfile) {
	meta := []string{d.ProviderOrDefault(), d.SourceOrTarget()}
	if d.Description != "" {
		meta = append(meta, d.Description)
	}
	b.WriteString(profHeading.Render(d.Name) + "  " + profMuted.Render(strings.Join(meta, "  ")) + "\n")
}

// writeProfileEntry writes one profile's name line and rule table.
func writeProfileEntry(b *strings.Builder, e dfpkg.ProfileEntry) {
	b.WriteString("  " + profProfile.Render("▸ "+e.Name) + "  " +
		profMuted.Render(fmt.Sprintf("%s, %s", plural(len(e.Rules), "rule", "rules"), plural(e.Commands, "command", "commands"))) + "\n")

	if len(e.Rules) == 0 {
		b.WriteString("    " + profMuted.Render("(no rules)") + "\n\n")
		return
	}

	rows := make([][]string, 0, len(e.Rules))
	for _, r := range e.Rules {
		typ := "copy"
		if r.Rule.IsLink() {
			typ = "link"
		}
		mode := "-"
		if r.Rule.Mode != 0 {
			mode = r.Rule.Mode.String()
		}
		rows = append(rows, []string{
			r.Rule.Source,
			r.Target,
			typ,
			mode,
			string(r.State),
			fmt.Sprint(len(r.Rule.Commands)),
		})
	}

	t := table.New().
		Border(lipgloss.HiddenBorder()).
		BorderTop(false).BorderBottom(false).BorderLeft(false).BorderRight(false).
		BorderHeader(false).BorderRow(false).BorderColumn(false).
		Headers("SOURCE", "TARGET", "TYPE", "MODE", "STATE", "CMDS").
		Rows(rows...).
		StyleFunc(func(row, col int) lipgloss.Style {
			if row == table.HeaderRow {
				return profTableHdr
			}
			if col == 2 {
				if e.Rules[row].Rule.IsLink() {
					return profLink.Padding(0, 1)
				}
				return profCopy.Padding(0, 1)
			}
			if col == 4 {
				return stateStyle(e.Rules[row].State).Padding(0, 1)
			}
			return profCell
		})

	for _, line := range strings.Split(t.String(), "\n") {
		b.WriteString("    " + line + "\n")
	}
	b.WriteString("\n")
}

// writeWarnings writes the warnings block at the end of the report.
func writeWarnings(b *strings.Builder, warnings []string) {
	b.WriteString(profWarn.Bold(true).Render("Warnings") + "\n")
	for _, w := range warnings {
		b.WriteString("  " + profWarn.Render("!") + " " + w + "\n")
	}
}

// stateStyle returns the foreground style for a rule state.
func stateStyle(s dfpkg.RuleState) lipgloss.Style {
	switch s {
	case dfpkg.RuleStateInstalled:
		return profInstall
	case dfpkg.RuleStateMissing:
		return profMissing
	default:
		return profPending
	}
}

// missingStat renders the missing count, highlighted only when non-zero.
func missingStat(n int) string {
	text := fmt.Sprintf("%d missing", n)
	if n == 0 {
		return profMuted.Render(text)
	}
	return profMissing.Render(text)
}

// count renders a bold numeric value.
func count(n int) string {
	return profValue.Render(fmt.Sprint(n))
}

// plural formats n with the singular or plural noun.
func plural(n int, singular, pluralForm string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, singular)
	}
	return fmt.Sprintf("%d %s", n, pluralForm)
}
