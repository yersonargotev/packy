package cli

import (
	"fmt"
	"io"

	"github.com/spf13/cobra"
	"github.com/yersonargotev/packy/internal/app"
	"github.com/yersonargotev/packy/internal/failurecode"
)

var errInteractiveRequired = failurecode.Error{Code: failurecode.UsageError, Message: "Apply requires an interactive terminal or --yes"}

var errControlledCheckInteractiveRequired = failurecode.Error{Code: failurecode.UsageError, Message: "recording a controlled runtime result requires an interactive terminal; a person must run packy check on this workstation after observing the check, and --yes is not accepted; use --dry-run to read the preview without a terminal"}

// approvalDeclined reports that a person answered no at an approval prompt.
func approvalDeclined(format string, args ...any) error {
	return failurecode.Error{Code: failurecode.ApprovalDeclined, Message: fmt.Sprintf(format, args...)}
}

// approver answers the consent prompts of one lifecycle command. An explicit
// --yes approves every prompt without reading input; otherwise an interactive
// terminal asks. Under --json the prompt goes to stderr so stdout holds only
// JSON documents.
type approver struct {
	terminal app.Terminal
	in       io.Reader
	out      io.Writer
	yes      bool
	echo     bool
}

func newApprover(cmd *cobra.Command, terminal app.Terminal) approver {
	yes, _ := cmd.Flags().GetBool("yes")
	jsonOutput, _ := cmd.Flags().GetBool("json")
	out := cmd.OutOrStdout()
	if jsonOutput {
		out = cmd.ErrOrStderr()
	}
	return approver{terminal: terminal, in: cmd.InOrStdin(), out: out, yes: yes, echo: !jsonOutput}
}

func addYesFlag(cmd *cobra.Command) {
	cmd.Flags().BoolP("yes", "y", false, "Approve every consent prompt of the fresh plan without asking")
}

func (a approver) ready() error {
	if a.yes || a.terminal.Interactive(a.in) {
		return nil
	}
	return errInteractiveRequired
}

func (a approver) approve(prompt string) (bool, error) {
	if err := a.ready(); err != nil {
		return false, err
	}
	if !a.yes {
		return a.terminal.Approve(a.in, a.out, prompt)
	}
	if a.echo {
		if _, err := fmt.Fprintf(a.out, "%s yes (--yes)\n", prompt); err != nil {
			return false, err
		}
	}
	return true, nil
}
