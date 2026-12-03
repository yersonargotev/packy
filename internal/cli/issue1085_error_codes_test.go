package cli

import (
	"testing"
)

func TestIssue1085CatalogRemoveOfAnUnregisteredCatalogIsUnknownCatalog(t *testing.T) {
	stdout, stderr, status := runIssue985(t, issue985Catalogs(t), "catalog", "remove", "nobody/none", "--json")
	if status != 1 || stderr != "catalog nobody/none is not registered\n" {
		t.Fatalf("catalog remove --json: status=%d stderr=%q stdout=%s", status, stderr, stdout)
	}
	if document := issue985Document(t, stdout, "command-failure.schema.json"); document != `{"schema_version":1,"report":"command-failure","command":"catalog remove","error":{"code":"unknown_catalog","message":"catalog nobody/none is not registered"}}` {
		t.Fatalf("command-failure = %s", document)
	}
	stdout, stderr, status = runIssue985(t, issue985Catalogs(t), "catalog", "remove", issue929OfficialCatalog, "--json")
	if status != 1 || stderr != "catalog yersonargotev/packy-catalog is built in and cannot be removed\n" {
		t.Fatalf("catalog remove official --json: status=%d stderr=%q stdout=%s", status, stderr, stdout)
	}
	if document := issue985Document(t, stdout, "command-failure.schema.json"); document != `{"schema_version":1,"report":"command-failure","command":"catalog remove","error":{"code":"invalid_arguments","message":"catalog yersonargotev/packy-catalog is built in and cannot be removed"}}` {
		t.Fatalf("command-failure = %s", document)
	}
}

func TestIssue1085CatalogRefreshOfAnUnregisteredCatalogIsUnknownCatalog(t *testing.T) {
	const message = "catalog nobody/packs is not registered; run `packy catalog list` to see registered catalogs, or `packy catalog add nobody/packs` to register it"
	stdout, stderr, status := runIssue985(t, issue985Catalogs(t), "catalog", "refresh", "nobody/packs", "--json")
	if status != 1 || stderr != message+"\n" {
		t.Fatalf("catalog refresh --json: status=%d stderr=%q stdout=%s", status, stderr, stdout)
	}
	if document := issue985Document(t, stdout, "catalog-refresh.schema.json"); document != `{"schema_version":3,"report":"catalog-refresh","catalogs":[{"repository":"nobody/packs","result":"failed","snapshot_id":null,"error":{"code":"unknown_catalog","message":"`+message+`"}}]}` {
		t.Fatalf("catalog-refresh = %s", document)
	}
}
