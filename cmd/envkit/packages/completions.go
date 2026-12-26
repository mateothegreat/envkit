package packages

import (
	"slices"
	"strings"

	"github.com/mateothegreat/envkit/envkit"
	"github.com/spf13/cobra"
)

// completePackageNames returns a Cobra ValidArgsFunction / flag completion
// callback that dynamically suggests package labels from opts.File along with
// their provider and description.
func completePackageNames(opts *Options) func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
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
		for _, p := range cfg.Plugins {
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

// completeProviders returns a Cobra flag completion callback listing all
// built-in provider names with descriptions.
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

// completeTags returns a Cobra flag completion callback suggesting unique tags
// declared in opts.File, supporting comma-separated values such as `--tags k8s,c<Tab>`.
func completeTags(opts *Options) func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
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
		for _, p := range cfg.Plugins {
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
