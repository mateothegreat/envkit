package main

import (
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"text/template"

	"github.com/charmbracelet/x/term"
	"github.com/spf13/cobra"
)

// ANSI SGR sequences aligned with envkit's terminal palette (see
// cmd/envkit/dotfiles/style.go). Emitted only when helpColorEnabled returns
// true for the target output writer.
const (
	ansiReset       = "\x1b[0m"
	ansiBold        = "\x1b[1m"
	ansiHeading     = "\x1b[1;38;5;213m" // bold pink/magenta for section headings
	ansiUsageCmd    = "\x1b[1;38;5;39m"  // bold azure for command paths
	ansiUsageArg    = "\x1b[38;5;214m"   // amber for positional placeholders
	ansiCommandName = "\x1b[1;38;5;42m"  // bold green for subcommand names
	ansiFlagName    = "\x1b[38;5;81m"    // cyan for flag names
	ansiFlagType    = "\x1b[38;5;214m"   // amber for flag value types
	ansiAlias       = "\x1b[38;5;42m"    // green for command aliases
	ansiExample     = "\x1b[38;5;81m"    // cyan for example commands
	ansiMuted       = "\x1b[38;5;245m"   // muted gray for defaults and hints
)

var registerHelpFuncsOnce sync.Once

// configureHelp registers colorized help and usage templates on root so every
// subcommand in the CLI inherits consistent ANSI-styled help output when
// writing to a terminal (and clean plain text when piped or NO_COLOR is set).
func configureHelp(root *cobra.Command) {
	registerHelpFuncsOnce.Do(func() {
		cobra.AddTemplateFuncs(template.FuncMap{
			"helpDesc":    helpDesc,
			"helpHeading": helpHeading,
			"helpUsage":   helpUsage,
			"helpAliases": helpAliases,
			"helpExample": helpExample,
			"helpCmd":     helpCmd,
			"helpFlags":   helpFlags,
			"helpFooter":  helpFooter,
		})
	})

	root.SetHelpTemplate(buildHelpTemplate(true, "$.OutOrStdout"))
	root.SetUsageTemplate(buildHelpTemplate(false, "$.OutOrStderr"))
}

// buildHelpTemplate constructs the Cobra template string for either Help
// (including the command description and writing to stdout) or Usage (omitting
// the description and writing to stderr).
func buildHelpTemplate(includeDescription bool, writerExpr string) string {
	var b strings.Builder
	if includeDescription {
		fmt.Fprintf(&b, "{{- with (or .Long .Short)}}{{helpDesc %s (. | trimTrailingWhitespaces)}}\n\n{{end -}}", writerExpr)
	}
	fmt.Fprintf(&b, `{{helpHeading %[1]s "Usage:"}}
{{- if .Runnable}}
  {{helpUsage %[1]s .UseLine}}
{{- end}}
{{- if .HasAvailableSubCommands}}
  {{helpUsage %[1]s (printf "%%s [command]" .CommandPath)}}
{{- end}}
{{- if and (not .Runnable) (not .HasAvailableSubCommands)}}
  {{helpUsage %[1]s .UseLine}}
{{- end}}
{{- if gt (len .Aliases) 0}}

{{helpHeading %[1]s "Aliases:"}}
  {{helpAliases %[1]s .NameAndAliases}}
{{- end}}
{{- if .HasExample}}

{{helpHeading %[1]s "Examples:"}}
{{helpExample %[1]s (.Example | trimTrailingWhitespaces)}}
{{- end}}
{{- if .HasAvailableSubCommands}}

{{helpHeading %[1]s "Commands:"}}
{{- range .Commands}}
{{- if (or .IsAvailableCommand (eq .Name "help"))}}
  {{helpCmd %[1]s (rpad .Name .NamePadding)}} {{.Short}}
{{- end}}
{{- end}}
{{- end}}
{{- if .HasAvailableLocalFlags}}

{{helpHeading %[1]s "Flags:"}}
{{helpFlags %[1]s (.LocalFlags.FlagUsages | trimTrailingWhitespaces)}}
{{- end}}
{{- if .HasAvailableInheritedFlags}}

{{helpHeading %[1]s "Global Flags:"}}
{{helpFlags %[1]s (.InheritedFlags.FlagUsages | trimTrailingWhitespaces)}}
{{- end}}
{{- if .HasHelpSubCommands}}

{{helpHeading %[1]s "Additional help topics:"}}
{{- range .Commands}}
{{- if .IsAdditionalHelpTopicCommand}}
  {{helpCmd %[1]s (rpad .CommandPath .CommandPathPadding)}} {{.Short}}
{{- end}}
{{- end}}
{{- end}}
{{- if .HasAvailableSubCommands}}

{{helpFooter %[1]s .CommandPath}}
{{- end}}
`, writerExpr)
	return b.String()
}

// helpColorEnabled reports whether ANSI escapes should be emitted to w.
// NO_COLOR always disables color; FORCE_COLOR or CLICOLOR_FORCE (non-empty and
// not "0") enables color even for non-TTY writers; otherwise color is enabled
// only when w is a terminal *os.File.
func helpColorEnabled(w io.Writer) bool {
	if os.Getenv("NO_COLOR") != "" {
		return false
	}
	if v := os.Getenv("FORCE_COLOR"); v != "" && v != "0" {
		return true
	}
	if v := os.Getenv("CLICOLOR_FORCE"); v != "" && v != "0" {
		return true
	}
	f, ok := w.(*os.File)
	if !ok || f == nil {
		return false
	}
	return term.IsTerminal(f.Fd())
}

func ansiWrap(code, s string) string {
	if s == "" {
		return ""
	}
	return code + s + ansiReset
}

// helpDesc highlights the lead summary line of a command description in bold
// while leaving any subsequent long-description paragraphs unstyled for easy
// reading.
func helpDesc(w io.Writer, desc string) string {
	if !helpColorEnabled(w) || desc == "" {
		return desc
	}
	first, rest, hasRest := strings.Cut(desc, "\n")
	if !hasRest {
		return ansiWrap(ansiBold, first)
	}
	return ansiWrap(ansiBold, first) + "\n" + rest
}

func helpHeading(w io.Writer, title string) string {
	if !helpColorEnabled(w) {
		return title
	}
	return ansiWrap(ansiHeading, title)
}

// helpUsage styles the command path in bold azure, positional argument
// placeholders (such as [package...] or <name>) in amber, and [flags]/[command]
// meta placeholders in muted gray.
func helpUsage(w io.Writer, line string) string {
	if !helpColorEnabled(w) {
		return line
	}
	tokens := strings.Fields(line)
	if len(tokens) == 0 {
		return line
	}

	var out []string
	var cmdParts []string
	flushCmd := func() {
		if len(cmdParts) > 0 {
			out = append(out, ansiWrap(ansiUsageCmd, strings.Join(cmdParts, " ")))
			cmdParts = nil
		}
	}

	for _, tok := range tokens {
		switch {
		case tok == "[flags]" || tok == "[command]":
			flushCmd()
			out = append(out, ansiWrap(ansiMuted, tok))
		case strings.HasPrefix(tok, "[") || strings.HasPrefix(tok, "<"):
			flushCmd()
			out = append(out, ansiWrap(ansiUsageArg, tok))
		default:
			cmdParts = append(cmdParts, tok)
		}
	}
	flushCmd()
	return strings.Join(out, " ")
}

func helpAliases(w io.Writer, aliases string) string {
	if !helpColorEnabled(w) {
		return aliases
	}
	parts := strings.Split(aliases, ",")
	for i, part := range parts {
		trimmed := strings.TrimSpace(part)
		prefix := ""
		if i > 0 {
			prefix = " "
		}
		parts[i] = prefix + ansiWrap(ansiAlias, trimmed)
	}
	return strings.Join(parts, ",")
}

func helpExample(w io.Writer, example string) string {
	if !helpColorEnabled(w) {
		return example
	}
	lines := strings.Split(example, "\n")
	for i, line := range lines {
		trimmed := strings.TrimLeft(line, " \t")
		if trimmed == "" {
			continue
		}
		indent := line[:len(line)-len(trimmed)]
		if strings.HasPrefix(trimmed, "#") {
			lines[i] = indent + ansiWrap(ansiMuted, trimmed)
		} else {
			lines[i] = indent + ansiWrap(ansiExample, trimmed)
		}
	}
	return strings.Join(lines, "\n")
}

// helpCmd styles a right-padded command name without coloring its trailing
// padding spaces so column alignment matches rpad exactly.
func helpCmd(w io.Writer, padded string) string {
	if !helpColorEnabled(w) {
		return padded
	}
	name := strings.TrimRight(padded, " ")
	spaces := padded[len(name):]
	return ansiWrap(ansiCommandName, name) + spaces
}

// helpFlags colorizes pflag FlagUsages output line-by-line while preserving
// every space so column alignment is identical to plain output.
func helpFlags(w io.Writer, usages string) string {
	if !helpColorEnabled(w) || usages == "" {
		return usages
	}
	lines := strings.Split(usages, "\n")
	for i, line := range lines {
		lines[i] = colorizeFlagLine(line)
	}
	return strings.Join(lines, "\n")
}

func colorizeFlagLine(line string) string {
	trimmed := strings.TrimLeft(line, " ")
	if trimmed == "" {
		return line
	}
	indent := line[:len(line)-len(trimmed)]

	// Continuation line of a wrapped flag description.
	if !strings.HasPrefix(trimmed, "-") {
		return indent + colorizeDefaultSuffix(trimmed)
	}

	var spec, gap, desc string
	if idx := strings.Index(trimmed, "  "); idx >= 0 {
		spec = trimmed[:idx]
		afterSpec := trimmed[idx:]
		desc = strings.TrimLeft(afterSpec, " ")
		gap = afterSpec[:len(afterSpec)-len(desc)]
	} else {
		spec = trimmed
	}

	flagNames, typeSep, flagType := splitFlagSpec(spec)
	var b strings.Builder
	b.WriteString(indent)
	b.WriteString(ansiWrap(ansiFlagName, flagNames))
	b.WriteString(typeSep)
	if flagType != "" {
		b.WriteString(ansiWrap(ansiFlagType, flagType))
	}
	b.WriteString(gap)
	if desc != "" {
		b.WriteString(colorizeDefaultSuffix(desc))
	}
	return b.String()
}

// splitFlagSpec divides a pflag specification such as "-c, --config string" or
// "-d, --debug[=true|false]" into flag names, separator whitespace, and type.
func splitFlagSpec(spec string) (names, sep, flagType string) {
	if idx := strings.IndexByte(spec, '['); idx >= 0 {
		return spec[:idx], "", spec[idx:]
	}
	if longIdx := strings.Index(spec, "--"); longIdx >= 0 {
		if sp := strings.IndexByte(spec[longIdx:], ' '); sp >= 0 {
			splitAt := longIdx + sp
			return spec[:splitAt], " ", spec[splitAt+1:]
		}
		return spec, "", ""
	}
	// Short-only flag (e.g. "-x string").
	if sp := strings.IndexByte(spec, ' '); sp >= 0 {
		return spec[:sp], " ", spec[sp+1:]
	}
	return spec, "", ""
}

func colorizeDefaultSuffix(desc string) string {
	if !strings.HasSuffix(desc, ")") {
		return desc
	}
	idx := strings.LastIndex(desc, " (default ")
	if idx < 0 {
		return desc
	}
	return desc[:idx+1] + ansiWrap(ansiMuted, desc[idx+1:])
}

func helpFooter(w io.Writer, commandPath string) string {
	quoted := fmt.Sprintf("%q", commandPath+" [command] --help")
	if !helpColorEnabled(w) {
		return "Use " + quoted + " for more information about a command."
	}
	return ansiWrap(ansiMuted, "Use ") +
		ansiWrap(ansiFlagName, quoted) +
		ansiWrap(ansiMuted, " for more information about a command.")
}
