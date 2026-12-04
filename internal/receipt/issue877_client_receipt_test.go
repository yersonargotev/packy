package receipt_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yersonargotev/packy/internal/pack"
	"github.com/yersonargotev/packy/internal/receipt"
)

func TestIssue877GlobalReceiptRejectsClientWithoutNativeRole(t *testing.T) {
	path := filepath.Join(t.TempDir(), "packs.json")
	document := []byte(`{"schema_version":2,"revision":1,"receipts":[{"pack":{"id":"shared","version":"1.0.0"},"surface":"agents","selection":{"mode":"all","roots":[],"client":"codex"},"resources":[{"kind":"skill","id":"guide"}],"projections":[]}]}`)
	if err := os.WriteFile(path, document, 0600); err != nil {
		t.Fatal(err)
	}
	_, err := receipt.NewFileActivationStore(path).LoadSnapshot(context.Background(), pack.SurfaceAgents)
	if err == nil || !strings.Contains(err.Error(), "client selection requires an installed native role") {
		t.Fatalf("receipt assigned an unselected runtime client: %v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != string(document) {
		t.Fatalf("rejected receipt changed: %q %v", got, err)
	}
}
