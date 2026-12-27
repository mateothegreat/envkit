package test

import (
	"context"
	"os/exec"
	"strings"
)

func NoLookPath(string) (string, error) { return "", exec.ErrNotFound }

type FakeRunner struct {
	Calls   []string
	Outputs map[string]string
}

func (f *FakeRunner) Run(_ context.Context, name string, args ...string) (string, error) {
	call := strings.TrimSpace(name + " " + strings.Join(args, " "))
	f.Calls = append(f.Calls, call)
	return f.Outputs[call], nil
}
