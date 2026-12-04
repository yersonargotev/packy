package cli

import (
	"encoding/json"
	"io"
	"slices"
	"strings"

	"github.com/yersonargotev/packy/internal/pack"
)

const packListJSONSchemaVersion = 2

type packListEntryJSON struct {
	ID          string         `json:"id"`
	Version     string         `json:"version"`
	Description string         `json:"description"`
	Surfaces    []pack.Surface `json:"surfaces"`
	Catalog     string         `json:"catalog_repository,omitempty"`
}

type packListJSON struct {
	SchemaVersion int                 `json:"schema_version"`
	Report        string              `json:"report"`
	Packs         []packListEntryJSON `json:"packs"`
}

func packListDocument(packs []pack.Pack) packListJSON {
	ordered := append([]pack.Pack{}, packs...)
	slices.SortFunc(ordered, func(a, b pack.Pack) int {
		return strings.Compare(a.ID, b.ID)
	})
	entries := make([]packListEntryJSON, 0, len(ordered))
	for _, p := range ordered {
		surfaces := append([]pack.Surface{}, p.Surfaces...)
		slices.Sort(surfaces)
		entries = append(entries, packListEntryJSON{
			ID: p.ID, Version: p.Version, Description: p.Description, Surfaces: surfaces, Catalog: p.CatalogRef.Repository,
		})
	}
	return packListJSON{SchemaVersion: packListJSONSchemaVersion, Report: "pack-list", Packs: entries}
}

func renderPackListJSON(w io.Writer, packs []pack.Pack) error {
	return json.NewEncoder(w).Encode(packListDocument(packs))
}
