package envkit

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

// Runner abstracts external command execution so [Manager] and providers can be
// tested deterministically with fake runners without spawning real processes.
type Runner interface {
	// Run executes the command named by name with arguments args, honoring ctx
	// for cancellation. It returns the command's captured stdout and any
	// execution error.
	Run(ctx context.Context, name string, args ...string) (string, error)
}

// DirRunner is an optional interface implemented by [Runner] backends that
// support executing a command in a specified working directory.
type DirRunner interface {
	// RunInDir behaves like [Runner.Run] with the child process's working
	// directory set to dir.
	RunInDir(ctx context.Context, dir, name string, args ...string) (string, error)
}

// ExecRunner is the production [Runner] backed by [os/exec.CommandContext].
//
// Command output is always captured into internal buffers so callers can parse
// stdout and error messages can include stderr. When Stdout or Stderr are
// non-nil, output is tee'd via [io.MultiWriter] so it also streams live to the
// terminal (used when targeting a single package on the CLI).
type ExecRunner struct {
	// Stdin, when non-nil, is attached to the child process's stdin (allowing
	// interactive prompts such as sudo when streaming a single package).
	Stdin io.Reader
	// Stdout, when non-nil, receives a live copy of the child process's stdout.
	Stdout io.Writer
	// Stderr, when non-nil, receives a live copy of the child process's stderr.
	Stderr io.Writer
	// Dir, when non-empty, sets the child process's working directory.
	Dir string
}

// Run executes name with args under ctx and returns the full captured stdout.
//
// Parameters:
//   - ctx: context controlling cancellation and timeouts of the child process.
//   - name: executable name or path (resolved via PATH by os/exec).
//   - args: command-line arguments passed to name.
//
// On non-zero exit or launch failure, Run returns whatever stdout was captured
// so far along with an error formatting the command line, underlying error,
// and trimmed stderr.
func (r ExecRunner) Run(ctx context.Context, name string, args ...string) (string, error) {
	return r.RunInDir(ctx, r.Dir, name, args...)
}

// RunInDir executes name with args under ctx in working directory dir (or the
// current process directory when dir is empty).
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
