package app

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"

	"github.com/charmbracelet/x/term"
	"github.com/yersonargotev/packy/internal/capabilitypack"
	"github.com/yersonargotev/packy/internal/claudecode"
)

// Env provides environment lookup behind a small interface so tests can run
// Packy against sandboxed HOME/config paths without mutating the real machine.
type Env interface {
	Getenv(key string) string
}

type osEnv struct{}

func (osEnv) Getenv(key string) string { return os.Getenv(key) }

// MapEnv is a test-friendly environment implementation.
type MapEnv map[string]string

func (m MapEnv) Getenv(key string) string { return m[key] }

// Runner is the seam for external tools such as brew, engram, and Claude Code.
// The App receives it through Options so tests can inject a fake.
type Runner interface {
	LookPath(name string) (string, error)
	Run(ctx context.Context, name string, args ...string) error
}

type execRunner struct{}

func (execRunner) LookPath(name string) (string, error) { return exec.LookPath(name) }

func (execRunner) Run(ctx context.Context, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func (execRunner) RunOutput(ctx context.Context, name string, args ...string) (string, string, int, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	exitCode := 0
	if cmd.ProcessState != nil {
		exitCode = cmd.ProcessState.ExitCode()
	}
	return stdout.String(), stderr.String(), exitCode, err
}

type outputRunner interface {
	RunOutput(context.Context, string, ...string) (string, string, int, error)
}

type claudeRunner struct{ runner Runner }

func (r claudeRunner) Run(ctx context.Context, command claudecode.Command) claudecode.Result {
	if runner, ok := r.runner.(outputRunner); ok {
		stdout, stderr, exitCode, err := runner.RunOutput(ctx, command.Executable, command.Args...)
		return claudecode.Result{Stdout: stdout, Stderr: stderr, ExitCode: exitCode, Err: err}
	}
	err := r.runner.Run(ctx, command.Executable, command.Args...)
	return claudecode.Result{Err: err}
}

// execClaudeRunner is the bounded output-capturing boundary required by
// Claude's version observation. Command.String remains the
// only renderable description, so environment values never enter errors.
type execClaudeRunner struct{}

func (execClaudeRunner) Run(ctx context.Context, command claudecode.Command) claudecode.Result {
	if command.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, command.Timeout)
		defer cancel()
	}
	cmd := exec.CommandContext(ctx, command.Executable, command.Args...)
	cmd.Env = append(os.Environ(), command.Env...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	result := claudecode.Result{Stdout: stdout.String(), Stderr: stderr.String(), Err: err, TimedOut: ctx.Err() == context.DeadlineExceeded}
	if exitErr, ok := err.(*exec.ExitError); ok {
		result.ExitCode = exitErr.ExitCode()
	}
	return result
}

var _ claudecode.Runner = execClaudeRunner{}

type candidateRunner struct{}

func (candidateRunner) LookPath(name string) (string, error) {
	return "", fmt.Errorf("host executable %q is unavailable in candidate workspaces", name)
}

func (candidateRunner) Run(context.Context, string, ...string) error {
	return errors.New("host execution is unavailable in candidate workspaces")
}

type runnerExternalExecutor struct{ runner Runner }

func (e runnerExternalExecutor) Execute(ctx context.Context, action capabilitypack.ProjectionAction) error {
	return e.runner.Run(ctx, action.Command, action.Args...)
}

// Terminal answers whether a person is at the terminal and asks them to
// approve a prompt.
type Terminal interface {
	Interactive(io.Reader) bool
	InteractiveSession(io.Reader, io.Writer) bool
	Approve(io.Reader, io.Writer, string) (bool, error)
}

type processTerminal struct{}

func (processTerminal) Interactive(in io.Reader) bool {
	input, ok := in.(*os.File)
	if !ok {
		return false
	}
	return term.IsTerminal(input.Fd())
}

func (processTerminal) InteractiveSession(in io.Reader, out io.Writer) bool {
	input, inputOK := in.(*os.File)
	output, outputOK := out.(*os.File)
	if !inputOK || !outputOK {
		return false
	}
	return term.IsTerminal(input.Fd()) && term.IsTerminal(output.Fd())
}

func (processTerminal) Approve(in io.Reader, out io.Writer, prompt string) (bool, error) {
	if _, err := fmt.Fprintf(out, "%s [y/N] ", prompt); err != nil {
		return false, err
	}
	answer, err := bufio.NewReader(in).ReadString('\n')
	if err != nil && err != io.EOF {
		return false, err
	}
	return strings.EqualFold(strings.TrimSpace(answer), "y") || strings.EqualFold(strings.TrimSpace(answer), "yes"), nil
}
