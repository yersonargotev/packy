package cli

import (
	"bytes"
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/yersonargotev/packy/internal/capabilitypack/testsupport"
)

// issue1031Prompts lists lifecycle commands that ask for approval: every
// declined prompt of issue1011Declines plus approved global and project
// applies.
func issue1031Prompts() []issue1011Decline {
	return append(issue1011Declines(),
		issue1011Decline{name: "approved global activation", setup: func(t *testing.T) (Options, *fakeTerminal, []string) {
			terminal := &fakeTerminal{interactive: true, approve: true}
			pack := testsupport.SkillVariants("issue1031")
			return newSyntheticCLIFixture(t, terminal, pack).options, terminal, []string{"activate", pack.ID(), "--surface", "agents"}
		}},
		issue1011Decline{name: "approved global deactivation", setup: func(t *testing.T) (Options, *fakeTerminal, []string) {
			terminal := &fakeTerminal{interactive: true, approve: true}
			pack := testsupport.SkillVariants("issue1031")
			opts := newSyntheticCLIFixture(t, terminal, pack).options
			if out, err := executeCommand(t, NewRootCommand(opts), "activate", pack.ID(), "--surface", "agents"); err != nil {
				t.Fatalf("activate: %v\n%s", err, out)
			}
			terminal.calls, terminal.prompts = 0, nil
			return opts, terminal, []string{"deactivate", pack.ID(), "--surface", "agents"}
		}},
		issue1011Decline{name: "approved project install", setup: func(t *testing.T) (Options, *fakeTerminal, []string) {
			pack := testsupport.CapabilityRich("issue1031")
			opts, terminal := issue1011ProjectInstalled(t, pack)
			return opts, terminal, []string{"install", pack.ID(), "--surface", "claude"}
		}},
	)
}

func TestIssue1031JSONLifecyclePromptsGoToStderr(t *testing.T) {
	for _, prompt := range issue1031Prompts() {
		t.Run(prompt.name, func(t *testing.T) {
			opts, terminal, args := prompt.setup(t)
			terminal.echo = true
			args = append(slices.Clone(args), "--json")
			var stdout, stderr bytes.Buffer
			Execute(context.Background(), opts, args, &stdout, &stderr)
			if terminal.calls == 0 {
				t.Fatalf("%v asked no approval\nstdout:\n%s\nstderr:\n%s", args, stdout.String(), stderr.String())
			}
			if len(jsonDocuments(t, stdout.String())) == 0 {
				t.Fatalf("%v wrote no JSON document", args)
			}
			for _, asked := range terminal.prompts {
				if !strings.Contains(stderr.String(), asked) {
					t.Fatalf("%v: prompt %q missing from stderr:\n%s", args, asked, stderr.String())
				}
			}
		})
	}
}

func TestIssue1031HumanLifecyclePromptsStayOnStdout(t *testing.T) {
	for _, prompt := range issue1031Prompts() {
		if prompt.name == "controlled check result" {
			continue // check --result always prompts on stderr
		}
		t.Run(prompt.name, func(t *testing.T) {
			opts, terminal, args := prompt.setup(t)
			terminal.echo = true
			var stdout, stderr bytes.Buffer
			Execute(context.Background(), opts, args, &stdout, &stderr)
			if terminal.calls == 0 {
				t.Fatalf("%v asked no approval", args)
			}
			for _, asked := range terminal.prompts {
				if !strings.Contains(stdout.String(), asked) || strings.Contains(stderr.String(), asked) {
					t.Fatalf("%v: prompt %q not on stdout only\nstdout:\n%s\nstderr:\n%s", args, asked, stdout.String(), stderr.String())
				}
			}
		})
	}
}
