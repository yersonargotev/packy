package cli

import (
	"strings"
	"testing"

	"github.com/yersonargotev/packy/internal/capabilitypack/testsupport"
	"github.com/yersonargotev/packy/internal/catalogstore"
)

func TestIssue1042OneInvocationChecksEachCatalogSnapshotOnce(t *testing.T) {
	first, second := testsupport.SkillVariants("catalog-first"), testsupport.SkillVariants("catalog-second")
	initialCommit, updatedCommit := strings.Repeat("a", 40), strings.Repeat("b", 40)
	source := &catalogSourceFixture{release: catalogReleaseFixture(t, initialCommit, first, second)}
	opts := newSyntheticCLIFixture(t, &fakeTerminal{interactive: true, approve: true}, first, second).options
	opts.catalogRootOverride = ""
	opts.CatalogSource = source
	if out, err := executeCommand(t, NewRootCommand(opts), "init"); err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	for _, args := range [][]string{{"activate", first.ID(), "--surface", "agents"}, {"activate", second.ID(), "--surface", "claude"}} {
		if out, err := executeCommand(t, NewRootCommand(opts), args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	source.release = catalogReleaseFixture(t, updatedCommit, first, second)
	if out, err := executeCommand(t, NewRootCommand(opts), "catalog", "refresh"); err != nil || !strings.Contains(out, updatedCommit) {
		t.Fatalf("catalog refresh: %v\n%s", err, out)
	}

	official := catalogstore.Official().Repository.String()
	selected, receipted := official+"@"+updatedCommit, official+"@"+initialCommit
	for _, test := range []struct {
		args []string
		want []string
	}{
		{[]string{"list"}, []string{selected}},
		{[]string{"status"}, []string{selected, receipted}},
		{[]string{"show", first.ID()}, []string{selected}},
		{[]string{"search", "guide", "--surface", "agents"}, []string{selected}},
	} {
		checks := map[string]int{}
		invocation := opts
		invocation.observeIntegrityCheck = func(repository catalogstore.Repository, id string) {
			checks[repository.String()+"@"+id]++
		}
		if out, err := executeCommand(t, NewRootCommand(invocation), test.args...); err != nil {
			t.Fatalf("%v: %v\n%s", test.args, err, out)
		}
		for snapshot, count := range checks {
			if count != 1 {
				t.Errorf("%v checked Catalog Snapshot %s %d times; want once", test.args, snapshot, count)
			}
		}
		for _, snapshot := range test.want {
			if checks[snapshot] == 0 {
				t.Errorf("%v served Catalog Snapshot %s without its integrity check: %v", test.args, snapshot, checks)
			}
		}
	}
}
