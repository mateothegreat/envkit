# envkit dotfiles profiles

Show every profile declared in `dotfiles.yaml` with its rules, the state of each rule on disk, and summary statistics.

## Usage

```bash
envkit dotfiles profiles                    # All dotfiles and profiles
envkit dotfiles profiles my-dotfiles        # Only one dotfile
envkit dotfiles profiles --profile dev      # Only the "dev" profile
```

## Flags

| Flag | Purpose |
|------|---------|
| `--profile` | Restrict output to these profile names (comma-separated or repeated) |

Positional arguments restrict the output to dotfiles with those names.

## Rule States

| State | Meaning |
|-------|---------|
| `installed` | Source exists and the target already exists |
| `pending` | Source exists and the target does not exist yet (`envkit dotfiles install --profile <name>` would install it) |
| `missing` | Source does not exist, for example a git repository that has not been cloned |

## Output

The report has three parts:

1. **Summary**: counts for dotfiles, profiles, rules (link/copy/backup), commands, and rule states.
2. **Listing**: one heading per dotfile, then one table per profile with `SOURCE`, `TARGET`, `MODE`, `STATE`, and `CMDS` columns.
3. **Warnings**: configuration problems that do not stop the report.

```
envkit dotfiles profiles
config  /Users/me/.config/envkit/dotfiles.yaml

Summary
  Dotfiles     1  (1 with profiles)
  Profiles     2  (dev, prod)
  Instances    2  (0 empty)
  Rules        3  link 0  copy 3  backup 0
  Commands     6
  State        0 installed  3 pending  0 missing
  Warnings     6

my-dotfiles  git  ~/.dotfiles  My dotfiles
  ▸ dev  2 rules, 4 commands
     SOURCE               TARGET                         MODE  STATE    CMDS
     dev/scripts/test.sh  /Users/me/demo/dev/test.sh     copy  pending  2
     dev/scripts/hello    /Users/me/demo/dev             copy  pending  2

  ▸ prod  1 rule, 2 commands
     SOURCE                TARGET                          MODE  STATE    CMDS
     prod/scripts/test.sh  /Users/me/demo/prod/test.sh     copy  pending  2

Warnings
  ! my-dotfiles[dev] rule[0] line 17: unknown key "owner" is ignored
```

Colors are applied only when output is a terminal. Piped output is plain text.

## Warnings

| Warning | Cause |
|---------|-------|
| `unknown key "<key>" is ignored` | A rule or profile contains a key that envkit does not read. Rules accept `source`, `target`, `link`, `type`, `mode`, `commands`, and `backup`. |
| `profile has no rules` | A profile is declared without any `rules`. |
| `validation: ...` | The configuration fails validation, for example a rule without `source`. |

Unrecognized keys are ignored at install time, so a misspelled key such as `targt` silently has no effect. Check this report after editing the file.
