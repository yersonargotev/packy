package cli

import (
	"strings"
	"testing"

	"github.com/yersonargotev/packy/internal/failurecode"
)

func TestIssue978VerboseWithJSONIsAUsageError(t *testing.T) {
	for _, args := range [][]string{
		{"activate", "matty", "--surface", "agents", "--verbose"},
		{"activate", "matty", "--surface", "agents", "--project", "--verbose"},
		{"update", "matty", "--surface", "agents", "--verbose"},
		{"deactivate", "matty", "--surface", "agents", "--verbose"},
		{"install", "matty", "--surface", "agents", "--dry-run", "--verbose"},
		{"uninstall", "matty", "--verbose"},
		{"status", "matty", "--surface", "agents", "--verbose"},
	} {
		assertFailureReport(t, failureTrigger{options: bareOptions, args: args, report: "command-failure", schema: "command-failure.schema.json", code: failurecode.UsageError}, args[0])
	}
}

func TestIssue978VerboseStatusNeedsOneGlobalPack(t *testing.T) {
	for _, args := range [][]string{{"status", "--verbose"}, {"status", "matty", "--project", "--verbose"}} {
		out, err := executeCommand(t, NewRootCommand(bareOptions(t)), args...)
		if err == nil || failurecode.Of(err) != failurecode.UsageError || !strings.Contains(err.Error(), "--verbose is valid only for status of one pack") {
			t.Fatalf("%v: err=%v\n%s", args, err, out)
		}
	}
}
