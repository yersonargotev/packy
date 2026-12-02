package capabilitypack

import (
	"context"
	"slices"
	"strings"

	"github.com/yersonargotev/packy/internal/failurecode"
)

// SkillSearchCandidate is the compact identity of one current catalog skill and
// the searched surfaces it is available on; show --surface holds the complete
// metadata.
type SkillSearchCandidate struct {
	QualifiedSkill string    `json:"qualified_skill"`
	Catalog        string    `json:"catalog"`
	PackID         string    `json:"pack_id"`
	PackVersion    string    `json:"pack_version"`
	Description    string    `json:"description"`
	AvailableOn    []Surface `json:"available_on"`
	Reason         string    `json:"reason"`
}

type SkillSearchReport struct {
	Query   string                 `json:"query"`
	Surface Surface                `json:"surface,omitempty"`
	Skills  []SkillSearchCandidate `json:"skills"`
}

// SkillSearch is a validated text query over one surface, or every supported
// surface when none is given.
type SkillSearch struct {
	terms   []string
	surface Surface
}

func NewSkillSearch(query []string, surface Surface) (SkillSearch, error) {
	if surface != "" {
		if err := validateDiscoverySurface(surface); err != nil {
			return SkillSearch{}, err
		}
	}
	terms := strings.Fields(strings.Join(query, " "))
	if len(terms) == 0 {
		return SkillSearch{}, failurecode.Error{Code: failurecode.InvalidArguments, Message: "search needs at least one query term; for example `packy search code review`"}
	}
	return SkillSearch{terms: terms, surface: surface}, nil
}

func (s SkillSearch) surfaces() []Surface {
	if s.surface != "" {
		return []Surface{s.surface}
	}
	return SupportedSurfaces()
}

func (s SkillSearch) matches(candidate SkillDiscovery) bool {
	fields := []string{strings.ToLower(candidate.QualifiedSkill), strings.ToLower(candidate.NativeName), strings.ToLower(candidate.Description)}
	for _, term := range s.terms {
		term = strings.ToLower(term)
		if !slices.ContainsFunc(fields, func(field string) bool { return strings.Contains(field, term) }) {
			return false
		}
	}
	return true
}

// SearchSkills filters the skills of every current Pack, across all selected
// Catalog Snapshots, without ranking them. A skill appears once; it matches
// when it matches on any searched surface, and lists the searched surfaces
// where it is available on demand.
func (c Catalog) SearchSkills(ctx context.Context, search SkillSearch) (SkillSearchReport, error) {
	packs, err := c.ListCurrent(ctx)
	if err != nil {
		return SkillSearchReport{}, err
	}
	report := SkillSearchReport{Query: strings.Join(search.terms, " "), Surface: search.surface, Skills: []SkillSearchCandidate{}}
	for _, pack := range packs {
		found := map[string]int{}
		reasons := map[string][]string{}
		for _, surface := range search.surfaces() {
			for _, candidate := range skillCandidates(packs, pack, surface) {
				if !search.matches(candidate) {
					continue
				}
				index, seen := found[candidate.QualifiedSkill]
				if !seen {
					index = len(report.Skills)
					found[candidate.QualifiedSkill] = index
					report.Skills = append(report.Skills, SkillSearchCandidate{QualifiedSkill: candidate.QualifiedSkill, Catalog: pack.CatalogRef.Repository, PackID: pack.ID, PackVersion: pack.Version, Description: candidate.Description, AvailableOn: []Surface{}})
				}
				if candidate.Compatible {
					report.Skills[index].AvailableOn = append(report.Skills[index].AvailableOn, surface)
				} else if !slices.Contains(reasons[candidate.QualifiedSkill], candidate.Reason) {
					reasons[candidate.QualifiedSkill] = append(reasons[candidate.QualifiedSkill], candidate.Reason)
				}
			}
		}
		for skill, index := range found {
			if len(report.Skills[index].AvailableOn) == 0 {
				report.Skills[index].Reason = strings.Join(reasons[skill], "; ")
			}
		}
	}
	slices.SortFunc(report.Skills, func(a, b SkillSearchCandidate) int {
		return strings.Compare(a.QualifiedSkill, b.QualifiedSkill)
	})
	return report, nil
}
