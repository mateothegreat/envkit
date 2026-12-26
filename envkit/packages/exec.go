// External command execution abstractions for packages.
//
// Purpose: decouple [Manager] and [Provider] implementations from direct
// os/exec subprocess spawning so command execution can be intercepted,
// streamed, captured, or stubbed uniformly.
//
// Value: providers run external tools through one contract while CLI commands
// toggle live terminal streaming and tests inject deterministic fake runners
// without touching the host system.
//
// Impact: every provider command invoked via [Manager.Exec],
// [Manager.ExecInDir], and [Manager.Query] routes through [Runner] (and
// optionally [DirRunner]). Changing cancellation, output capture, or error
// formatting alters behavior across all 12 built-in providers and CLI actions.

package packages

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"
)

// Runner executes external commands on behalf of [Manager] and [Provider]
// implementations.
//
// Why it exists: abstracting subprocess execution behind a single-method
// interface lets unit tests assert exact command sequences and simulate output
// or failures without spawning real binaries.
//
// Constraints: implementations must be safe for concurrent calls because
// [Manager.Install], [Manager.Upgrade], [Manager.Status], [Manager.Inspect],
// and [Manager.InstalledVersions] invoke Run from multiple worker goroutines.
//
// Example:
//
//	type stubRunner struct{}
//
//	func (stubRunner) Run(_ context.Context, name string, args ...string) (string, error) {
//		return "1.0.0\n", nil
//	}
type Runner interface {
	// Run executes name with args under ctx and returns captured stdout.
	//
	// Arguments:
	//   - ctx: context controlling cancellation and deadlines.
	//   - name: executable name or filesystem path.
	//   - args: command-line arguments passed verbatim to name.
	//
	// Returns the captured standard output (which may be non-empty even on
	// error) and any launch, cancellation, or non-zero exit error.
	Run(ctx context.Context, name string, args ...string) (string, error)
}

// DirRunner is an optional interface implemented by [Runner] backends that can
// run a command in an explicit working directory.
//
// Purpose: allows callers such as [Manager.RunCommandsInDir] and curl
// installer scripts to execute commands inside a specific checkout or
// temporary directory without mutating the parent process's working directory.
//
// Value: keeps per-command directory selection safe under concurrent workers,
// where process-wide os.Chdir would race across goroutines.
//
// Impact: [Manager.ExecInDir] type-asserts [Manager.Runner] to DirRunner; when
// a custom [Runner] does not implement DirRunner, [Manager.ExecInDir] silently
// falls back to [Runner.Run] and ignores dir.
type DirRunner interface {
	// RunInDir behaves like [Runner.Run] with the child process's working
	// directory set to dir (inheriting the current directory when dir is empty).
	RunInDir(ctx context.Context, dir, name string, args ...string) (string, error)
}

// ExecRunner is the production [Runner] and [DirRunner] backed by
// [os/exec.CommandContext].
//
// Role and lifecycle: a stateless value-type configuration struct attached to
// [Manager.Runner] or called directly by CLI discovery helpers. It holds no
// locks or OS handles and may be copied freely.
//
// Zero value: usable. A zero ExecRunner runs commands silently in capture-only
// mode (inheriting the process working directory, closing child stdin, and
// buffering stdout/stderr without streaming to a terminal).
//
// Field invariants: stdout and stderr are always buffered internally even when
// Stdout or Stderr are non-nil, so callers can parse output and errors still
// include stderr. Concurrency safety depends on any attached Stdin, Stdout,
// and Stderr streams being safe for concurrent use (batch CLI runs therefore
// switch to a zero ExecRunner while single-package runs attach terminal I/O).
type ExecRunner struct {
	// Stdin, when non-nil, is attached to the child process's stdin (allowing
	// interactive prompts such as sudo when targeting a single package).
	Stdin io.Reader
	// Stdout, when non-nil, receives a live copy of the child process's stdout
	// via [io.MultiWriter] alongside internal capture.
	Stdout io.Writer
	// Stderr, when non-nil, receives a live copy of the child process's stderr
	// via [io.MultiWriter] alongside internal capture.
	Stderr io.Writer
	// Dir, when non-empty, sets the default working directory for
	// [ExecRunner.Run]. Ignored by [ExecRunner.RunInDir], which takes dir
	// explicitly.
	Dir string
}

// Run executes name with args under ctx in directory r.Dir, returning captured
// stdout. It delegates directly to [ExecRunner.RunInDir] with r.Dir.
//
// Examples:
//
//	out, err := (envkit.ExecRunner{}).Run(ctx, "brew", "list", "--versions")
//	out, err = envkit.ExecRunner{Dir: "/tmp/repo"}.Run(ctx, "git", "status")
func (r ExecRunner) Run(ctx context.Context, name string, args ...string) (string, error) {
	return r.RunInDir(ctx, r.Dir, name, args...)
}

// RunInDir executes name with args under ctx in working directory dir and
// returns the full captured stdout.
//
// Purpose: spawns an OS child process with graceful Ctrl+C cancellation,
// optional live output teeing, and diagnostic stderr wrapping on failure.
//
// Value: callers receive parseable stdout and rich errors containing the full
// command line and trimmed stderr without duplicating [os/exec.Cmd] plumbing.
//
// Impact: spawns an external process; inherits the parent process environment.
// On context cancellation, sends [os.Interrupt] instead of an immediate kill so
// package managers such as Homebrew can release locks, then enforces a 5-second
// WaitDelay before force-killing and closing I/O pipes.
//
// Why it exists: standard [os/exec.CommandContext] sends SIGKILL immediately on
// cancellation, which leaves package-manager lock files behind.
//
// Arguments:
//   - ctx: context controlling cancellation and timeouts; must be non-nil.
//   - dir: working directory for the child process; empty inherits the current
//     process directory (does not fall back to r.Dir).
//   - name: executable name or path, resolved via PATH by [os/exec].
//   - args: command-line arguments passed directly to name without shell
//     interpolation.
//
// Returns:
//   - stdout: full captured standard output, including partial output written
//     before failure.
//   - err: nil on exit status 0, or a wrapped error formatted as
//     `<name> <args>: <underlying err>: <trimmed stderr>`. Underlying exec
//     errors (such as [*os/exec.ExitError]) remain unwrappable via [errors.As].
//
// Constraints: safe for concurrent calls when r.Stdin, r.Stdout, and r.Stderr
// are nil or concurrency-safe.
//
// Examples:
//
//	r := envkit.ExecRunner{Stdout: os.Stdout, Stderr: os.Stderr}
//	out, err := r.RunInDir(ctx, "/tmp/checkout", "sh", "-c", "./install.sh")
//
//	out, err = (envkit.ExecRunner{}).RunInDir(ctx, "", "go", "env", "GOBIN")
func (r ExecRunner) RunInDir(
	ctx context.Context,
	dir, name string,
	args ...string,
) (string, error) {
	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, name, args...)
	// On cancellation, interrupt the command like Ctrl+C would so tools such
	// as brew can clean up, then force-kill if it has not exited in time.
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	cmd.WaitDelay = 5 * time.Second
	cmd.Dir = dir
	cmd.Stdin = r.Stdin
	cmd.Stdout = &stdout

	cmd.Stderr = &stderr
	if r.Stdout != nil {
		cmd.Stdout = io.MultiWriter(&stdout, r.Stdout)
	}
	if r.Stderr != nil {
		cmd.Stderr = io.MultiWriter(&stderr, r.Stderr)
	}
	if err := cmd.Run(); err != nil {
		return stdout.String(), fmt.Errorf("%s %s: %w: %s",
			name, strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), nil
}
