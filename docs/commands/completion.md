# `envkit completion`

Generate shell completion scripts with dynamic completion for commands, package names, flags like`--tags`, and `--provider`.

[← Back to CLI Reference](./../cli-reference.md)

## Usage

```sh
envkit completion <bash|zsh|fish|powershell>
```

## Examples

Run the following command and restart your shell (i.e.: `exec -l zsh` or `exec -l bash`):

```sh
# zsh (current shell)
eval "$(envkit completion zsh)"

# zsh persist to ~/.zshrc
echo 'eval "$(envkit completion zsh)"' >> ~/.zshrc

# zsh (persist in an fpath completion directory - best option)
envkit completion zsh > "${fpath[1]}/_envkit"
# Clear zsh completion cache for changes to take effect
rm ~/.cache/zsh/.zcompdump*
# Then start a new zsh shell

# bash
eval "$(envkit completion bash)"

# fish
envkit completion fish | source
```

## Dynamic Completions

- **Package names**: Suggests package labels declared in your active `packages.yaml` along with provider and description hints, omitting names already entered on the command line.
- `**--provider**`: Suggests all 12 supported providers (and supports comma-separated lists like `--provider brew,u<Tab>`).
- `**--tags**`: Suggests tags present in your `packages.yaml` (and supports comma-separated lists like `--tags k8s,c<Tab>`).
