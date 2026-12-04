package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"github.com/yersonargotev/packy/internal/app"
	"github.com/yersonargotev/packy/internal/failurecode"
)

// Execute runs the Packy command line and returns its exit status. When args
// request --json, a failed command leaves exactly one Failure Report on stdout.
// Every failure also writes one human-readable line to stderr.
func Execute(ctx context.Context, opts app.Options, args []string, stdout, stderr io.Writer) int {
	root := NewRootCommand(opts)
	root.SetOut(stdout)
	root.SetErr(stderr)
	err := execute(ctx, root, args, "")
	if err == nil {
		return 0
	}
	fmt.Fprintln(stderr, err)
	return 1
}

type commandFailureReport struct {
	SchemaVersion int               `json:"schema_version"`
	Report        string            `json:"report"`
	Command       string            `json:"command"`
	Error         failurecode.Error `json:"error"`
}

// execute runs a command tree. When args request JSON and no command reported
// the failure itself, it writes the command-failure report. parent is the
// command path that leads to a nested tree, empty for the Packy root.
func execute(ctx context.Context, root *cobra.Command, args []string, parent string) error {
	if args == nil {
		args = []string{}
	}
	root.SetArgs(args)
	command, err := root.ExecuteContextC(ctx)
	if err == nil || !jsonRequested(args) || isReported(err) {
		return err
	}
	report := commandFailureReport{SchemaVersion: 1, Report: "command-failure", Command: commandPath(parent, command), Error: failurecode.For(err)}
	if writeErr := json.NewEncoder(root.OutOrStdout()).Encode(report); writeErr != nil {
		return errors.Join(err, writeErr)
	}
	return reported(err)
}

// jsonRequested reports whether the command line asks for JSON, even when the
// command does not define --json or flag parsing fails. Arguments after --
// belong to the command, not to Packy's flags.
func jsonRequested(args []string) bool {
	requested := false
	for _, argument := range args {
		if argument == "--" {
			break
		}
		if argument == "--json" {
			requested = true
		} else if value, ok := strings.CutPrefix(argument, "--json="); ok {
			if parsed, err := strconv.ParseBool(value); err == nil {
				requested = parsed
			}
		}
	}
	return requested
}

// commandPath names command without the name of its tree's root.
func commandPath(parent string, command *cobra.Command) string {
	path := strings.TrimPrefix(strings.TrimPrefix(command.CommandPath(), command.Root().Name()), " ")
	return strings.TrimSpace(parent + " " + path)
}

// reportedError marks a failure whose command already wrote its complete
// Failure Report, so execute writes no second document.
type reportedError struct{ err error }

func (e reportedError) Error() string { return e.err.Error() }
func (e reportedError) Unwrap() error { return e.err }

func reported(err error) error {
	if err == nil {
		return nil
	}
	return reportedError{err: err}
}

func isReported(err error) bool {
	var done reportedError
	return errors.As(err, &done)
}

func reportedWhen(jsonOutput bool, err error) error {
	if jsonOutput {
		return reported(err)
	}
	return err
}

// classifyUsageErrors gives the usage_error code to every flag, argument, and
// required-flag error of a command tree that no domain code describes.
func classifyUsageErrors(root *cobra.Command) {
	root.SetFlagErrorFunc(func(cmd *cobra.Command, err error) error {
		// Cobra falls back to the group for an unknown subcommand and parses
		// flags before it reports the argument, so name the command instead.
		if args := cmd.Flags().Args(); cmd.HasSubCommands() && len(args) > 0 {
			return usageErrorf("unknown command %q for %q", args[0], cmd.CommandPath())
		}
		return classify(err, failurecode.UsageError)
	})
	var visit func(*cobra.Command)
	visit = func(command *cobra.Command) {
		validate := command.Args
		if validate == nil {
			validate = cobra.ArbitraryArgs
		}
		command.Args = func(cmd *cobra.Command, args []string) error {
			err := validate(cmd, args)
			if err == nil {
				err = cmd.ValidateRequiredFlags()
			}
			if err == nil {
				err = cmd.ValidateFlagGroups()
			}
			return classify(err, failurecode.UsageError)
		}
		for _, child := range command.Commands() {
			visit(child)
		}
	}
	visit(root)
}

func usageErrorf(format string, args ...any) error {
	return failurecode.Wrap(failurecode.UsageError, fmt.Errorf(format, args...))
}
