package cataloglayout

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidateProjectRejectsFileLargerThanIndexLimit(t *testing.T) {
	project, origin := writeValidProject(t)
	path := filepath.Join(project, "skills", "guide", "SKILL.md")
	if err := os.Truncate(path, (8<<20)+1); err != nil {
		t.Fatal(err)
	}

	_, err := ValidateProject(context.Background(), project, originResolver{"upstream": origin})
	if err == nil || !strings.Contains(err.Error(), "exceeds maximum file size") {
		t.Fatalf("error = %v, want maximum file size rejection", err)
	}
}

func TestValidateProjectStopsWhenContextIsCanceled(t *testing.T) {
	project, origin := writeValidProject(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := ValidateProject(ctx, project, originResolver{"upstream": origin})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
}

func TestValidateProjectStopsWhenContextIsCanceledByOriginResolver(t *testing.T) {
	project, origin := writeValidProject(t)
	ctx, cancel := context.WithCancel(context.Background())

	_, err := ValidateProject(ctx, project, cancelingOriginResolver{root: origin, cancel: cancel})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
}

type cancelingOriginResolver struct {
	root   string
	cancel context.CancelFunc
}

func (r cancelingOriginResolver) Resolve(_ context.Context, _ Origin) (string, error) {
	r.cancel()
	return r.root, nil
}

func TestValidateProjectRejectsTooManyIndexedEntries(t *testing.T) {
	project, origin := writeValidProject(t)
	for index := 0; index < 1024; index++ {
		name := fmt.Sprintf("file-%04d", index)
		writeFile(t, filepath.Join(project, "skills", "guide", name), "x", 0o644)
		writeFile(t, filepath.Join(origin, "guide", name), "x", 0o644)
	}

	_, err := ValidateProject(context.Background(), project, originResolver{"upstream": origin})
	if err == nil || !strings.Contains(err.Error(), "exceeds maximum entry count") {
		t.Fatalf("error = %v, want maximum entry count rejection", err)
	}
}

func TestValidateProjectRejectsIndexedPathThatIsTooDeep(t *testing.T) {
	project, origin := writeValidProject(t)
	components := make([]string, 30)
	for index := range components {
		components[index] = fmt.Sprintf("level-%02d", index)
	}
	projectPath := filepath.Join(append([]string{project, "skills", "guide"}, components...)...)
	originPath := filepath.Join(append([]string{origin, "guide"}, components...)...)
	writeFile(t, filepath.Join(projectPath, "deep.txt"), "deep", 0o644)
	writeFile(t, filepath.Join(originPath, "deep.txt"), "deep", 0o644)

	_, err := ValidateProject(context.Background(), project, originResolver{"upstream": origin})
	if err == nil || !strings.Contains(err.Error(), "exceeds maximum path depth") {
		t.Fatalf("error = %v, want maximum path depth rejection", err)
	}
}

func TestValidateProjectRejectsAggregateBytesAboveIndexLimit(t *testing.T) {
	project, origin := writeValidProject(t)
	for index := 0; index < 9; index++ {
		name := fmt.Sprintf("large-%02d", index)
		for _, path := range []string{
			filepath.Join(project, "skills", "guide", name),
			filepath.Join(origin, "guide", name),
		} {
			writeFile(t, path, "", 0o644)
			if err := os.Truncate(path, 8<<20); err != nil {
				t.Fatal(err)
			}
		}
	}

	_, err := ValidateProject(context.Background(), project, originResolver{"upstream": origin})
	if err == nil || !strings.Contains(err.Error(), "exceeds maximum aggregate size") {
		t.Fatalf("error = %v, want maximum aggregate size rejection", err)
	}
}
