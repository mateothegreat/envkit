package packages

import (
	"slices"
	"strings"

	"github.com/mateothegreat/envkit/envkit"
	"github.com/spf13/cobra"
)

// completePackageNames returns a Cobra ValidArgsFunction / flag completion
// callback that suggests package labels from opts.File with provider and
// description annotations.
//
// Purpose: enables shell tab-completion for positional package arguments and
// `--dependency` flags across `packages` subcommands.
//
// Value: excludes labels already present in args, matches prefixes
// case-insensitively, and attaches tab-separated Cobra descriptions
// (`"<label>\t<provider>: <description>"`).
//
// Impact: invokes [Options.Resolve] (mutating opts.File if unset) and reads
// opts.File from disk on each completion request. Silently returns nil on load
// errors so broken or missing manifests never pollute shell completion output.
//
// Arguments:
//   - opts: non-nil shared CLI options used to locate the manifest.
//
// Returns a Cobra completion callback that always returns
// [cobra.ShellCompDirectiveNoFileComp].
//
// Examples:
//
//	cmd.ValidArgsFunction = completePackageNames(opts)
//	_ = cmd.RegisterFlagCompletionFunc("dependency", completePackageNames(opts))
func completePackageNames(
	opts *Options,
) func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
	return func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		opts.Resolve()
		cfg, err := envkit.Load(opts.File)
		if err != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		used := make(map[string]bool, len(args))
		for _, a := range args {
			used[a] = true
		}
		prefix := strings.ToLower(toComplete)
		var out []string
		for _, p := range cfg.Packages {
			label := p.Label()
			if label == "" || used[label] {
				continue
			}
			if prefix != "" && !strings.HasPrefix(strings.ToLower(label), prefix) {
				continue
			}
			desc := p.Provider
			if p.Description != "" {
				desc = p.Provider + ": " + p.Description
			}
			if desc != "" {
				out = append(out, label+"\t"+desc)
			} else {
				out = append(out, label)
			}
		}
		return out, cobra.ShellCompDirectiveNoFileComp
	}
}

// completeProviders returns a Cobra flag completion callback suggesting all
// built-in provider names from [wizardProviders] with descriptions, supporting
// comma-separated lists such as `--provider brew,m<Tab>`.
//
// Purpose: gives users discoverable provider names and descriptions during
// shell tab-completion on `--provider` flags.
//
// Value: supports multi-value comma-separated completion while omitting
// providers already present before the last comma.
//
// Impact: backed by [wizardProviders]; adding or renaming a built-in provider
// updates completions automatically when [wizardProviders] is updated.
//
// Returns a Cobra completion callback that always returns
// [cobra.ShellCompDirectiveNoFileComp].
//
// Examples:
//
//	_ = cmd.RegisterFlagCompletionFunc("provider", completeProviders())
func completeProviders() func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
	return func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		base, partial := splitCommaCompletion(toComplete)
		existing := commaSet(base)
		prefix := strings.ToLower(partial)
		var out []string
		for _, opt := range wizardProviders {
			if existing[strings.ToLower(opt.name)] {
				continue
			}
			if prefix != "" && !strings.HasPrefix(strings.ToLower(opt.name), prefix) {
				continue
			}
			out = append(out, base+opt.name+"\t"+opt.desc)
		}
		return out, cobra.ShellCompDirectiveNoFileComp
	}
}

// completeTags returns a Cobra flag completion callback suggesting sorted,
// unique tags declared in opts.File, supporting comma-separated values such as
// `--tags k8s,p<Tab>`.
//
// Purpose: lets users tab-complete manifest tags without remembering exact
// tag spellings across subcommands.
//
// Value: deduplicates tags case-insensitively across both the manifest and
// values already typed before the last comma, and sorts results alphabetically.
//
// Impact: calls [Options.Resolve] and reads opts.File from disk on each
// invocation; silently returns nil on load failure.
//
// Arguments:
//   - opts: non-nil shared CLI options used to locate the manifest.
//
// Returns a Cobra completion callback that always returns
// [cobra.ShellCompDirectiveNoFileComp].
//
// Examples:
//
//	_ = cmd.RegisterFlagCompletionFunc("tags", completeTags(opts))
func completeTags(
	opts *Options,
) func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
	return func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		opts.Resolve()
		cfg, err := envkit.Load(opts.File)
		if err != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		base, partial := splitCommaCompletion(toComplete)
		existing := commaSet(base)
		prefix := strings.ToLower(partial)

		seen := make(map[string]bool)
		var tags []string
		for _, p := range cfg.Packages {
			for _, t := range p.Tags {
				lt := strings.ToLower(strings.TrimSpace(t))
				if lt == "" || seen[lt] || existing[lt] {
					continue
				}
				seen[lt] = true
				if prefix == "" || strings.HasPrefix(lt, prefix) {
					tags = append(tags, base+t)
				}
			}
		}
		slices.Sort(tags)
		return tags, cobra.ShellCompDirectiveNoFileComp
	}
}

// splitCommaCompletion splits s at its last comma into base (including the
// trailing comma) and partial, or ("", s) when s contains no comma.
func splitCommaCompletion(s string) (base, partial string) {
	if idx := strings.LastIndex(s, ","); idx >= 0 {
		return s[:idx+1], s[idx+1:]
	}
	return "", s
}

func commaSet(base string) map[string]bool {
	out := make(map[string]bool)
	for _, part := range strings.Split(base, ",") {
		p := strings.ToLower(strings.TrimSpace(part))
		if p != "" {
			out[p] = true
		}
	}
	return out
}
