// Package dotfiles re-exports types from parent envkit package for internal use.
package dotfiles

import "github.com/mateothegreat/envkit/envkit"

// Dotfile is re-exported from the parent envkit package.
type Dotfile = envkit.Dotfile

// Profile is re-exported from the parent envkit package.
type Profile = envkit.Profile

// Rule is re-exported from the parent envkit package.
type Rule = envkit.Rule
