package providers

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/mateothegreat/envkit/envkit/packages"
)

// DockerProvider runs a free-form `docker run ...` command to create a
// container and removes that container on uninstall.
//
// Purpose: lets packages.yaml describe a long-running Docker service (such as
// a web UI) with the exact `docker run` invocation the user already knows.
//
// Value: the container name and published port are read from the command, so
// uninstall can remove the container and the URL can point at the service.
//
// Impact: Install runs the command through `sh -c` so `$HOME` and other shell
// variables expand. Uninstall runs `docker rm -f <name>`, which deletes the
// container and any unsaved state inside it.
//
// The zero value is ready to use.
//
// Examples:
//
//	dp := providers.DockerProvider{}
//	err := dp.Install(ctx, mgr, packages.Package{
//		Name:    "taskwarrior-webui",
//		Provider: "docker",
//		Package: "docker run -d -p 8080:80 --name taskwarrior-webui dcsunset/taskwarrior-webui:3",
//	})
type DockerProvider struct{}

// DockerRun is the subset of a `docker run` command that envkit needs.
type DockerRun struct {
	// Name is the value of --name, which identifies the container.
	Name string
	// HostPort is the host port of the first -p/--publish mapping, or "" when
	// no host port is published.
	HostPort string
}

// dockerRunValueFlags lists `docker run` flags that consume the following
// argument, so their values are never mistaken for flags or the image name.
var dockerRunValueFlags = map[string]bool{
	"-e": true, "--env": true, "--env-file": true,
	"-v": true, "--volume": true, "--mount": true,
	"-w": true, "--workdir": true,
	"-u": true, "--user": true,
	"-l": true, "--label": true,
	"-m": true, "--memory": true,
	"--cpus": true, "--platform": true, "--hostname": true,
	"--network": true, "--net": true, "--restart": true,
	"--entrypoint": true, "--log-driver": true,
}

// ParseDockerRun parses a `docker run ...` command string and returns its
// container name and first published host port.
//
// Purpose: gives the add wizard, the CLI, and [DockerProvider] one shared view
// of the command.
//
// Value: callers can derive the service URL at add time and fail fast when
// --name is missing.
//
// Impact: returns an error for commands that do not start with `docker run`
// or that omit --name, which would leave uninstall without a container name.
//
// Arguments:
//   - command: the free-form command, which may span lines with trailing
//     backslashes and may quote arguments.
//
// Returns the parsed [DockerRun], or an error describing the problem.
//
// Examples:
//
//	run, err := providers.ParseDockerRun(
//		"docker run -d -p 8080:80 --name taskwarrior-webui dcsunset/taskwarrior-webui:3",
//	)
//	// run.Name == "taskwarrior-webui", run.HostPort == "8080"
func ParseDockerRun(command string) (DockerRun, error) {
	words, err := splitShellWords(command)
	if err != nil {
		return DockerRun{}, err
	}
	if len(words) < 2 || words[0] != "docker" || words[1] != "run" {
		return DockerRun{}, errors.New(`docker command must start with "docker run"`)
	}

	var run DockerRun
	for i := 2; i < len(words); i++ {
		w := words[i]
		if !strings.HasPrefix(w, "-") {
			break // first positional argument is the image
		}
		name, value, hasEq := strings.Cut(w, "=")
		switch {
		case name == "--name":
			run.Name = valueOrNext(value, hasEq, words, &i)
		case name == "-p" || name == "--publish":
			spec := valueOrNext(value, hasEq, words, &i)
			if run.HostPort == "" {
				run.HostPort = hostPortOf(spec)
			}
		case dockerRunValueFlags[name] && !hasEq:
			i++
		}
	}
	if run.Name == "" {
		return DockerRun{}, errors.New("docker run command needs --name <container>")
	}
	return run, nil
}

// valueOrNext returns the flag value taken from the same word after "=" or
// from the following word, advancing *i past it when it is taken from there.
func valueOrNext(value string, hasEq bool, words []string, i *int) string {
	if hasEq {
		return value
	}
	if *i+1 < len(words) {
		*i++
		return words[*i]
	}
	return ""
}

// hostPortOf extracts the host port from a -p spec such as "8080:80",
// "127.0.0.1:8080:80", or "80/tcp". It returns "" when no host port is set.
func hostPortOf(spec string) string {
	spec = strings.TrimSuffix(spec, "/tcp")
	spec = strings.TrimSuffix(spec, "/udp")
	parts := strings.Split(spec, ":")
	switch len(parts) {
	case 2:
		return parts[0]
	case 3:
		return parts[1]
	}
	return ""
}

// splitShellWords splits command into words the way sh would for the subset
// used by docker run lines: single and double quotes, backslash escapes, and
// backslash-newline continuations.
func splitShellWords(command string) ([]string, error) {
	command = strings.ReplaceAll(command, "\\\r\n", "")
	command = strings.ReplaceAll(command, "\\\n", "")

	var words []string
	var cur strings.Builder
	inWord := false
	var quote rune
	runes := []rune(command)
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		switch {
		case quote == '\'':
			if r == '\'' {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
		case quote == '"':
			switch {
			case r == '"':
				quote = 0
			case r == '\\' && i+1 < len(runes) && strings.ContainsRune(`"\$`+"`", runes[i+1]):
				i++
				cur.WriteRune(runes[i])
			default:
				cur.WriteRune(r)
			}
		case r == '\'' || r == '"':
			quote = r
			inWord = true
		case r == '\\' && i+1 < len(runes):
			i++
			cur.WriteRune(runes[i])
			inWord = true
		case r == ' ' || r == '\t' || r == '\n':
			if inWord {
				words = append(words, cur.String())
				cur.Reset()
				inWord = false
			}
		default:
			cur.WriteRune(r)
			inWord = true
		}
	}
	if quote != 0 {
		return nil, fmt.Errorf("unterminated %c quote in docker command", quote)
	}
	if inWord {
		words = append(words, cur.String())
	}
	return words, nil
}

// dockerContainer returns the container name for p, parsed from its command.
func dockerContainer(p packages.Package) (string, error) {
	run, err := ParseDockerRun(p.PkgName())
	if err != nil {
		return "", err
	}
	return run.Name, nil
}

// CheckURL accepts any url and validates the docker command in p.Package.
//
// Arguments:
//   - p: package entry being validated; p.Package must hold a `docker run` command.
//
// Returns nil when the command parses, or the parse error otherwise.
//
// Examples:
//
//	err := (providers.DockerProvider{}).CheckURL(packages.Package{
//		Name:    "web",
//		Package: "docker run -d --name web nginx",
//	})
func (DockerProvider) CheckURL(p packages.Package) error {
	if p.Package == "" {
		return errors.New("docker needs a docker run command in package")
	}
	if _, err := ParseDockerRun(p.Package); err != nil {
		return err
	}
	return nil
}

// Install runs the docker run command in p.Package through `sh -c`.
//
// Impact: starts a detached container. Fails if a container with the same
// name already exists, so [DockerProvider.Upgrade] removes it first.
//
// Arguments:
//   - ctx: context controlling cancellation of the command.
//   - m: non-nil manager used for Exec calls.
//   - p: package entry whose p.Package holds the docker run command.
//
// Returns any parse or command error.
//
// Examples:
//
//	err := (providers.DockerProvider{}).Install(ctx, mgr, pkg)
func (DockerProvider) Install(ctx context.Context, m *packages.Manager, p packages.Package) error {
	if _, err := ParseDockerRun(p.PkgName()); err != nil {
		return err
	}
	_, err := m.Exec(ctx, "sh", "-c", p.PkgName())
	return err
}

// Upgrade removes the existing container, then runs the command again.
//
// Arguments:
//   - ctx: context controlling cancellation of the commands.
//   - m: non-nil manager used for Exec calls.
//   - p: package entry to upgrade.
//
// Returns any error from the install step. A missing container is not an error.
//
// Examples:
//
//	err := (providers.DockerProvider{}).Upgrade(ctx, mgr, pkg)
func (d DockerProvider) Upgrade(ctx context.Context, m *packages.Manager, p packages.Package) error {
	if name, err := dockerContainer(p); err == nil {
		_, _ = m.Exec(ctx, "docker", "rm", "-f", name)
	}
	return d.Install(ctx, m, p)
}

// Uninstall deletes the container named in p.Package via `docker rm -f`.
//
// Impact: removes the container and any data stored only inside it.
//
// Arguments:
//   - ctx: context controlling cancellation of `docker rm`.
//   - m: non-nil manager used for Exec calls.
//   - p: package entry whose p.Package holds the docker run command.
//
// Returns any parse error or the error from `docker rm -f`.
//
// Examples:
//
//	err := (providers.DockerProvider{}).Uninstall(ctx, mgr, pkg)
func (DockerProvider) Uninstall(ctx context.Context, m *packages.Manager, p packages.Package) error {
	name, err := dockerContainer(p)
	if err != nil {
		return err
	}
	_, err = m.Exec(ctx, "docker", "rm", "-f", name)
	return err
}

// Status reports whether the container named in p.Package exists.
//
// Arguments:
//   - ctx: context controlling the query.
//   - m: non-nil manager used for Query calls.
//   - p: package entry whose p.Package holds the docker run command.
//
// Returns (true, nil) when `docker container inspect` succeeds, or (false, nil)
// when the container is missing or Docker is unavailable.
//
// Examples:
//
//	ok, err := (providers.DockerProvider{}).Status(ctx, mgr, pkg)
func (DockerProvider) Status(ctx context.Context, m *packages.Manager, p packages.Package) (bool, error) {
	name, err := dockerContainer(p)
	if err != nil {
		return false, nil
	}
	out, err := m.Query(ctx, "docker", "container", "inspect", "--format", "{{.State.Status}}", name)
	if err != nil {
		return false, nil
	}
	return strings.TrimSpace(out) != "", nil
}
