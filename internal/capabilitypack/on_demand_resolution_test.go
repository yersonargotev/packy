package capabilitypack

import (
	"strings"
	"testing"
)

func onDemandPack(resources ...Resource) Pack {
	return Pack{ID: "demo", Version: "1.0.0", Selectable: true, Surfaces: []Surface{SurfaceClaude}, Resources: resources}
}

func onDemandSkill(id string, requires ...string) Resource {
	return Resource{
		Kind: "skill", ID: id, Source: "skills/" + id, Requires: requires, Notices: []string{"notice:mit"},
		Bindings: []Binding{{Surface: SurfaceClaude, Projection: "skill", Name: id, Invocation: "/" + id, Mode: "native", Sharing: "exclusive"}},
		OnDemand: &OnDemandSkill{Protocol: "skill-tree-v1", Prerequisites: []string{}},
	}
}

func TestResolveOnDemandAcceptsSelfReferencingNotice(t *testing.T) {
	notice := Resource{Kind: "notice", ID: "mit", Source: "notices/mit", Notices: []string{"notice:mit"}}
	closure, err := ResolveOnDemand([]Pack{onDemandPack(onDemandSkill("guide"), notice)}, "demo:guide", SurfaceClaude)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	var identities []string
	for _, item := range closure {
		identities = append(identities, item.Resource.Kind+":"+item.Resource.ID)
	}
	if strings.Join(identities, ",") != "skill:guide,notice:mit" {
		t.Fatalf("closure = %v", identities)
	}
}

func TestResolveOnDemandIncludesSharedNoticeChainOnce(t *testing.T) {
	license := Resource{Kind: "notice", ID: "mit", Source: "notices/mit", Notices: []string{"notice:adaptations"}}
	adaptations := Resource{Kind: "notice", ID: "adaptations", Source: "notices/adaptations", Notices: []string{"notice:mit"}}
	pack := onDemandPack(onDemandSkill("a", "skill:b"), onDemandSkill("b"), license, adaptations)
	closure, err := ResolveOnDemand([]Pack{pack}, "demo:a", SurfaceClaude)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	var identities []string
	for _, item := range closure {
		identities = append(identities, item.Resource.Kind+":"+item.Resource.ID)
	}
	if strings.Join(identities, ",") != "skill:a,skill:b,notice:mit,notice:adaptations" {
		t.Fatalf("closure = %v", identities)
	}
}

func TestResolveOnDemandRejectsRequiresCycle(t *testing.T) {
	notice := Resource{Kind: "notice", ID: "mit", Source: "notices/mit"}
	pack := onDemandPack(onDemandSkill("a", "skill:b"), onDemandSkill("b", "skill:a"), notice)
	_, err := ResolveOnDemand([]Pack{pack}, "demo:a", SurfaceClaude)
	if err == nil || !strings.Contains(err.Error(), "on-demand dependency cycle at demo:skill:a") {
		t.Fatalf("err = %v", err)
	}
}
