package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/yersonargotev/packy/internal/failurecode"
)

// failureCodeEnums locates the error.code enum of every current Failure
// Report schema.
var failureCodeEnums = []struct {
	schema string
	path   []any
}{
	{"cli/v1/command-failure.schema.json", []any{"properties", "error", "properties", "code", "enum"}},
	{"cli/v1/skill-access.schema.json", []any{"properties", "error", "properties", "code", "enum"}},
	{"cli/v1/catalog-validation.schema.json", []any{"properties", "error", "properties", "code", "enum"}},
	{"cli/v1/catalog-build.schema.json", []any{"properties", "error", "properties", "code", "enum"}},
	{"cli/v1/catalog-publication.schema.json", []any{"properties", "error", "properties", "code", "enum"}},
	{"cli/v1/catalog-candidate-transition.schema.json", []any{"properties", "error", "properties", "code", "enum"}},
	{"cli/v1/plugin-export.schema.json", []any{"properties", "error", "properties", "code", "enum"}},
	{"cli/v3/catalog-refresh.schema.json", []any{"properties", "catalogs", "items", "properties", "error", "properties", "code", "enum"}},
	{"cli/v17/pack-lifecycle.schema.json", []any{"oneOf", 2, "properties", "error", "properties", "code", "enum"}},
	{"project/v2/project-failure.schema.json", []any{"properties", "error", "properties", "code", "enum"}},
	{"project/v2/project-verification.schema.json", []any{"properties", "error", "properties", "code", "enum"}},
	{"project/v6/project-status.schema.json", []any{"properties", "error", "properties", "code", "enum"}},
	{"cli/v15/pack-status.schema.json", []any{"properties", "error", "properties", "code", "enum"}},
}

// assertCommandFailure checks that stdout holds exactly one valid
// command-failure report for command and returns its error code.
func assertCommandFailure(t *testing.T, stdout, command string) failurecode.Code {
	t.Helper()
	documents := jsonDocuments(t, stdout)
	if len(documents) != 1 {
		t.Fatalf("stdout holds %d JSON documents, want one command-failure report:\n%s", len(documents), stdout)
	}
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	assertStructuredOutput(t, root, "command-failure.schema.json", documents[0])
	var report commandFailureReport
	if err := json.Unmarshal([]byte(documents[0]), &report); err != nil {
		t.Fatal(err)
	}
	if report.Command != command {
		t.Fatalf("command-failure command = %q, want %q", report.Command, command)
	}
	return report.Error.Code
}

// jsonDocuments splits stdout into its JSON documents and fails on any other
// output.
func jsonDocuments(t *testing.T, stdout string) []string {
	t.Helper()
	decoder := json.NewDecoder(strings.NewReader(stdout))
	var documents []string
	for decoder.More() {
		var document json.RawMessage
		if err := decoder.Decode(&document); err != nil {
			t.Fatalf("stdout is not a JSON document stream: %v\n%s", err, stdout)
		}
		documents = append(documents, string(document))
	}
	return documents
}

func TestFailureSchemasEnumerateTheFailureCodeVocabulary(t *testing.T) {
	want := make([]string, 0, len(failurecode.Codes()))
	for _, code := range failurecode.Codes() {
		want = append(want, string(code))
	}
	for _, current := range failureCodeEnums {
		data, err := os.ReadFile(filepath.Join("..", "..", "schemas", current.schema))
		if err != nil {
			t.Fatal(err)
		}
		var node any
		if err := json.Unmarshal(data, &node); err != nil {
			t.Fatalf("%s: %v", current.schema, err)
		}
		for _, step := range current.path {
			switch step := step.(type) {
			case string:
				node = node.(map[string]any)[step]
			case int:
				node = node.([]any)[step]
			}
		}
		var got []string
		for _, value := range node.([]any) {
			got = append(got, value.(string))
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s error.code enum = %v, want %v", current.schema, got, want)
		}
	}
}
