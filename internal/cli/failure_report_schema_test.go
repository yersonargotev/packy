package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/yersonargotev/packy/internal/failurecode"
)

// failureCodeEnums locates the error.code enum of every current Failure
// Report schema.
var failureCodeEnums = []struct {
	schema string
	path   []any
}{
	{"cli/v1/skill-access.schema.json", []any{"properties", "error", "properties", "code", "enum"}},
	{"cli/v1/catalog-validation.schema.json", []any{"properties", "error", "properties", "code", "enum"}},
	{"cli/v1/catalog-build.schema.json", []any{"properties", "error", "properties", "code", "enum"}},
	{"cli/v1/catalog-publication.schema.json", []any{"properties", "error", "properties", "code", "enum"}},
	{"cli/v1/catalog-candidate-transition.schema.json", []any{"properties", "error", "properties", "code", "enum"}},
	{"cli/v1/plugin-export.schema.json", []any{"properties", "error", "properties", "code", "enum"}},
	{"cli/v14/pack-lifecycle.schema.json", []any{"oneOf", 2, "properties", "error", "properties", "code", "enum"}},
	{"project/v2/project-failure.schema.json", []any{"properties", "error", "properties", "code", "enum"}},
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
