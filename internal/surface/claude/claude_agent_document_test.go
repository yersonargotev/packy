package claude

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yersonargotev/packy/internal/lifecycle"
	"github.com/yersonargotev/packy/internal/pack"
	"github.com/yersonargotev/packy/internal/readiness"
)

func TestRenderClaudeClaudeAgentExactBytesAndEffectiveDependency(t *testing.T) {
	authority := &pack.AgentAuthority{PermissionMode: "default", Authorities: []pack.AuthorityRecord{
		{Portable: "browser", Declarations: []string{"optional-mode:browser-network:browser", "tool:browser"}, Outcome: "fallback", ClaudeTools: []string{}, Fallback: "static evidence-only analysis"},
		{Portable: "commit", Declarations: []string{"optional-mode:privileged-shipping:commit"}, Outcome: "guarded", ClaudeTools: []string{"Bash"}, Fallback: "none"},
		{Portable: "deploy", Declarations: []string{"optional-mode:privileged-shipping:deploy"}, Outcome: "guarded", ClaudeTools: []string{"Bash"}, Fallback: "none"},
		{Portable: "filesystem", Declarations: []string{"permission:filesystem"}, Outcome: "native", ClaudeTools: []string{"Glob", "Grep", "Read"}, Fallback: "none"},
		{Portable: "network", Declarations: []string{"optional-mode:browser-network:network"}, Outcome: "fallback", ClaudeTools: []string{}, Fallback: "static evidence-only analysis"},
		{Portable: "package-manager", Declarations: []string{"optional-mode:package-tools:package-manager"}, Outcome: "native", ClaudeTools: []string{"Bash"}, Fallback: "report commands without running them"},
		{Portable: "process", Declarations: []string{"optional-mode:package-tools:process", "permission:process"}, Outcome: "native", ClaudeTools: []string{"Bash"}, Fallback: "report commands without running them"},
		{Portable: "subagent", Declarations: []string{"optional-mode:specialist-fanout:subagent"}, Outcome: "fallback", ClaudeTools: []string{}, Fallback: "sequential single-agent analysis"},
	}}
	agent := pack.Resource{
		Kind: "agent", ID: "code-reviewer", Description: "Portable catalog description", Requires: []string{"skill:using-agent-skills"},
		Bindings: []pack.Binding{{Surface: pack.SurfaceClaude, Projection: "agent", Name: "addy-code-reviewer", Capabilities: []pack.SurfaceCapability{{
			Type: pack.SurfaceCapabilityClaudeAgentDocument, ClaudeAgentDocument: &pack.ClaudeAgentDocumentCapability{
				Skills: []pack.ResourceIdentity{{Kind: "skill", ID: "using-agent-skills"}}, Authority: *authority,
			},
		}}}},
	}
	pack := pack.Pack{ID: "addy", Version: "1.1.0", Resources: []pack.Resource{
		agent,
		{Kind: "skill", ID: "using-agent-skills", Bindings: []pack.Binding{{Surface: pack.SurfaceClaude, Projection: "skill", Name: "addy-using-agent-skills"}}},
	}}
	source := []byte("---\nname: code-reviewer\ndescription: \"Review: exactly.\"\n---\n\n# Review\n\nKeep these body bytes.  \n")
	got, err := renderClaudeAgentDocument(pack, agent, agent.Bindings[0], source)
	if err != nil {
		t.Fatal(err)
	}
	want := []byte("---\n" +
		"name: addy-code-reviewer\n" +
		"description: \"Review: exactly.\"\n" +
		"permissionMode: default\n" +
		"tools: Bash, Glob, Grep, Read\n" +
		"skills:\n" +
		"  - addy-using-agent-skills\n" +
		"---\n\n" +
		"## Packy authority contract\n\n" +
		"Reviewed policy guidance only; this document does not establish runtime authorization or observed usability.\n\n" +
		"- permission_mode: default\n" +
		"- browser: declarations=[optional-mode:browser-network:browser, tool:browser]; outcome=fallback; claude_tools=[none]; fallback=static evidence-only analysis\n" +
		"- commit: declarations=[optional-mode:privileged-shipping:commit]; outcome=guarded; claude_tools=[Bash]; fallback=none\n" +
		"- deploy: declarations=[optional-mode:privileged-shipping:deploy]; outcome=guarded; claude_tools=[Bash]; fallback=none\n" +
		"- filesystem: declarations=[permission:filesystem]; outcome=native; claude_tools=[Glob, Grep, Read]; fallback=none\n" +
		"- network: declarations=[optional-mode:browser-network:network]; outcome=fallback; claude_tools=[none]; fallback=static evidence-only analysis\n" +
		"- package-manager: declarations=[optional-mode:package-tools:package-manager]; outcome=native; claude_tools=[Bash]; fallback=report commands without running them\n" +
		"- process: declarations=[optional-mode:package-tools:process, permission:process]; outcome=native; claude_tools=[Bash]; fallback=report commands without running them\n" +
		"- subagent: declarations=[optional-mode:specialist-fanout:subagent]; outcome=fallback; claude_tools=[none]; fallback=sequential single-agent analysis\n\n" +
		"# Review\n\nKeep these body bytes.  \n")
	if !bytes.Equal(got, want) {
		t.Fatalf("rendered bytes differ\nwant:\n%s\ngot:\n%s", want, got)
	}
	for _, forbidden := range []string{"\npermissions:", "\nmodel:", "\neffort:", "\nmemory:", "\nbackground:", "\nhooks:", "\nmcp:", "\nisolation:", "\ninitial-prompt:"} {
		if strings.Contains(string(got), forbidden) {
			t.Fatalf("render contains forbidden field %q", forbidden)
		}
	}
}

func TestDecodeClaudeAgentSourceRejectsNegativeTwins(t *testing.T) {
	valid := "---\nname: reviewer\ndescription: Review exactly\n---\n\nBody\n"
	tests := map[string][]byte{
		"invalid UTF-8":       append([]byte(valid), 0xff),
		"no frontmatter":      []byte("name: reviewer\n"),
		"unterminated":        []byte("---\nname: reviewer\n"),
		"unknown key":         []byte(strings.Replace(valid, "description:", "model: x\ndescription:", 1)),
		"duplicate name":      []byte(strings.Replace(valid, "name: reviewer", "name: reviewer\nname: reviewer", 1)),
		"missing description": []byte(strings.Replace(valid, "description: Review exactly\n", "", 1)),
		"malformed line":      []byte(strings.Replace(valid, "description: Review exactly", "description Review exactly", 1)),
	}
	for name, source := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := decodeClaudeAgentSource(source); err == nil {
				t.Fatal("accepted invalid Claude agent source")
			}
		})
	}
}

func TestRenderClaudeClaudeAgentRejectsPortableAndDependencyDrift(t *testing.T) {
	authority := pack.AgentAuthority{PermissionMode: "default"}
	base := pack.Resource{Kind: "agent", ID: "reviewer", Description: "Review", Requires: []string{"skill:using-agent-skills"}}
	binding := pack.Binding{Surface: pack.SurfaceClaude, Projection: "agent", Name: "reviewer", Capabilities: []pack.SurfaceCapability{{Type: pack.SurfaceCapabilityClaudeAgentDocument, ClaudeAgentDocument: &pack.ClaudeAgentDocumentCapability{Skills: []pack.ResourceIdentity{{Kind: "skill", ID: "using-agent-skills"}}, Authority: authority}}}}
	base.Bindings = []pack.Binding{binding}
	skill := pack.Resource{Kind: "skill", ID: "using-agent-skills", Bindings: []pack.Binding{{Surface: pack.SurfaceClaude, Projection: "skill", Name: "using-agent-skills"}}}
	source := []byte("---\nname: reviewer\ndescription: Review\n---\n\nBody")
	tests := []struct {
		name   string
		agent  pack.Resource
		pack   pack.Pack
		source []byte
	}{
		{"name drift", base, pack.Pack{Resources: []pack.Resource{skill}}, bytes.Replace(source, []byte("name: reviewer"), []byte("name: other"), 1)},
		{"missing require", func() pack.Resource { r := base; r.Requires = nil; return r }(), pack.Pack{Resources: []pack.Resource{skill}}, source},
		{"missing binding", base, pack.Pack{}, source},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := renderClaudeAgentDocument(tt.pack, tt.agent, binding, tt.source); err == nil {
				t.Fatal("accepted drift")
			}
		})
	}
}

func TestOptionalAuthorityReadinessIsCompleteCanonicalAndSeparate(t *testing.T) {
	pack := pack.Pack{Contract: pack.Contract{OptionalModes: []pack.OptionalMode{
		{ID: "browser-network", Authorities: []string{"browser", "network"}, Fallback: "static evidence-only analysis"},
		{ID: "privileged-shipping", Authorities: []string{"commit", "deploy"}, Fallback: "none"},
	}}}
	auth := AuthorizationObservation{
		PolicyObserved: true, ToolPermissionObserved: true,
		OptionalAuthorities: []OptionalAuthorityAvailability{
			{ModeID: "privileged-shipping", Authority: "commit", State: readiness.OptionalAuthorityAvailable},
			{ModeID: "browser-network", Authority: "browser", State: readiness.OptionalAuthorityUnavailable},
		},
	}
	got, err := optionalAuthorityReadiness(pack, auth)
	if err != nil {
		t.Fatal(err)
	}
	want := []readiness.OptionalAuthorityObservation{
		{ModeID: "browser-network", Authority: "browser", State: readiness.OptionalAuthorityUnavailable, Fallback: "static evidence-only analysis"},
		{ModeID: "browser-network", Authority: "network", State: readiness.OptionalAuthorityUnknown, Fallback: "static evidence-only analysis"},
		{ModeID: "privileged-shipping", Authority: "commit", State: readiness.OptionalAuthorityAvailable, Fallback: "none"},
		{ModeID: "privileged-shipping", Authority: "deploy", State: readiness.OptionalAuthorityUnknown, Fallback: "none"},
	}
	if len(got) != len(want) {
		t.Fatalf("optional authorities = %#v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("optional authorities[%d] = %#v, want %#v", i, got[i], want[i])
		}
	}

	auth.OptionalAuthorities = append(auth.OptionalAuthorities, auth.OptionalAuthorities[0])
	if _, err := optionalAuthorityReadiness(pack, auth); err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Fatalf("duplicate optional authority error = %v", err)
	}
	auth.OptionalAuthorities = []OptionalAuthorityAvailability{{ModeID: "unknown", Authority: "browser", State: readiness.OptionalAuthorityAvailable}}
	if _, err := optionalAuthorityReadiness(pack, auth); err == nil || !strings.Contains(err.Error(), "undeclared") {
		t.Fatalf("undeclared optional authority error = %v", err)
	}
}

func TestRuntimeEvidenceInvalidatesOnHostPrecedencePolicyAndPortableIdentityChanges(t *testing.T) {
	p := pack.Pack{
		ID: "addy", Version: "1.1.0",
		Resources: []pack.Resource{{
			Kind: "agent", ID: "code-reviewer",
			Bindings: []pack.Binding{{Surface: pack.SurfaceClaude, Projection: "agent", Name: "code-reviewer"}},
		}},
		Contract: pack.Contract{OptionalModes: []pack.OptionalMode{{
			ID: "browser-network", Authorities: []string{"browser"}, Fallback: "static evidence-only analysis",
		}}},
	}
	projection := lifecycle.ObservedProjection{
		ID: "agent:code-reviewer", Goal: lifecycle.ProjectionPresent,
		ObservedFingerprint: "definition", DesiredFingerprint: "definition",
		Action: lifecycle.ProjectionAction{
			ID: "agent:code-reviewer", Kind: ActionAgentFile, Target: "/sandbox/.claude/agents/code-reviewer.md",
		},
	}
	auth := AuthorizationObservation{
		PolicyObserved: true, ToolPermissionObserved: true,
		OptionalAuthorities: []OptionalAuthorityAvailability{{
			ModeID: "browser-network", Authority: "browser", State: readiness.OptionalAuthorityUnavailable,
		}},
	}
	evidence := NewRuntimeEvidence(p, projection, "2.1.203", auth, "loading")
	adapter := (&SurfaceAdapter{}).WithRuntimeEvidence(staticRuntimeEvidence([]RuntimeEvidence{evidence}))
	if usable, observed, _ := adapter.runtimeReadiness(context.Background(), p, []lifecycle.ObservedProjection{projection}, VersionObservation{Version: "2.1.203"}, auth); !usable || !observed {
		t.Fatal("matching runtime evidence was not accepted")
	}
	tests := []struct {
		name       string
		projection lifecycle.ObservedProjection
		auth       AuthorizationObservation
	}{
		{name: "host target", projection: func() lifecycle.ObservedProjection {
			changed := projection
			changed.Action.Target = "/other/.claude/agents/code-reviewer.md"
			return changed
		}(), auth: auth},
		{name: "precedence", projection: projection, auth: func() AuthorizationObservation {
			changed := auth
			changed.Shadowed = true
			return changed
		}()},
		{name: "policy", projection: projection, auth: func() AuthorizationObservation {
			changed := auth
			changed.ToolPermissionObserved = false
			return changed
		}()},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if usable, observed, _ := adapter.runtimeReadiness(context.Background(), p, []lifecycle.ObservedProjection{test.projection}, VersionObservation{Version: "2.1.203"}, test.auth); usable || observed {
				t.Fatal("stale runtime evidence remained valid")
			}
		})
	}
	changedAuthority := auth
	changedAuthority.OptionalAuthorities = []OptionalAuthorityAvailability{{
		ModeID: "browser-network", Authority: "browser", State: readiness.OptionalAuthorityAvailable,
	}}
	if usable, observed, _ := adapter.runtimeReadiness(context.Background(), p, []lifecycle.ObservedProjection{projection}, VersionObservation{Version: "2.1.203"}, changedAuthority); !usable || !observed {
		t.Fatal("optional-authority availability incorrectly invalidated required readiness evidence")
	}
	renamed := p
	renamed.Resources = append([]pack.Resource(nil), p.Resources...)
	renamed.Resources[0].ID = "portable-reviewer"
	if usable, observed, _ := adapter.runtimeReadiness(context.Background(), renamed, []lifecycle.ObservedProjection{projection}, VersionObservation{Version: "2.1.203"}, auth); usable || observed {
		t.Fatal("portable resource identity change did not invalidate runtime evidence")
	}
}

func TestClaudeAgentDocumentCapabilityWorksForSyntheticPack(t *testing.T) {
	bundle, p := claudeCompositeFixture(t)
	p.ID = "synthetic-agents"
	p.Resources[0].ID = "using-agent-skills"
	p.Resources[0].Bindings[0].Name = "using-agent-skills"
	authority := codeReviewerAuthority()
	agent := pack.Resource{
		Kind: "agent", ID: "code-reviewer", Description: "Portable catalog description",
		Source: "agents/code-reviewer.md", Requires: []string{"skill:using-agent-skills"},
		Bindings: []pack.Binding{{
			Surface: pack.SurfaceClaude, Projection: "agent", Name: "addy-code-reviewer",
			Capabilities: []pack.SurfaceCapability{{
				Type: pack.SurfaceCapabilityClaudeAgentDocument,
				ClaudeAgentDocument: &pack.ClaudeAgentDocumentCapability{
					Skills: []pack.ResourceIdentity{{Kind: "skill", ID: "using-agent-skills"}}, Authority: *authority,
				},
			}},
		}},
	}
	p.Resources = append(p.Resources, agent)
	p.Contract.OptionalModes = []pack.OptionalMode{{
		ID: "browser-network", Authorities: []string{"browser", "network"}, Fallback: "static evidence-only analysis",
	}}
	source := []byte("---\nname: code-reviewer\ndescription: Review changes exactly\n---\n\n# Code reviewer\n\nPreserve this body.\n")
	writeClaudeFixtureFile(t, bundle, agent.Source, source, 0o644)

	home := t.TempDir()
	layout := NewCanonicalLayout(home)
	var ownership OwnershipSnapshot
	provider := OwnershipSnapshotFunc(func(context.Context) (OwnershipSnapshot, error) { return ownership, nil })
	auth := AuthorizationObservation{
		PolicyObserved: true, ToolPermissionObserved: true,
		OptionalAuthorities: []OptionalAuthorityAvailability{
			{ModeID: "browser-network", Authority: "browser", State: readiness.OptionalAuthorityUnavailable},
			{ModeID: "browser-network", Authority: "network", State: readiness.OptionalAuthorityUnknown},
		},
	}
	adapter := NewSurfaceAdapterWithAuthorization(bundle, layout, filepath.Join(home, "state"), "claude", &recordingRunner{result: Result{Stdout: "2.1.203"}}, provider, AuthorizationObserverFunc(func(context.Context) AuthorizationObservation { return auth }))

	missing, err := adapter.InspectSurface(context.Background(), lifecycle.SurfaceTransition{ObservedAt: testObservedAt, Desired: p})
	if err != nil {
		t.Fatal(err)
	}
	if len(missing.Projections) != 2 || missing.Readiness.Authorized || missing.Readiness.Usable {
		t.Fatalf("missing inspection = %#v", missing)
	}
	actions := []lifecycle.ProjectionAction{missing.Projections[0].Action, missing.Projections[1].Action}
	var agentTarget, skillTarget string
	for _, action := range actions {
		switch action.Kind {
		case ActionAgentFile:
			agentTarget = action.Target
		case ActionSkillTree:
			skillTarget = action.Target
		}
	}
	if err := os.MkdirAll(filepath.Dir(agentTarget), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(agentTarget, []byte("foreign"), 0o644); err != nil {
		t.Fatal(err)
	}
	if applyErr := adapter.ApplyProjections(context.Background(), actions); applyErr == nil {
		t.Fatal("foreign agent collision was accepted")
	}
	if _, err := os.Stat(skillTarget); !os.IsNotExist(err) {
		t.Fatalf("collision partially installed dependency: %v", err)
	}
	if got, err := os.ReadFile(agentTarget); err != nil || string(got) != "foreign" {
		t.Fatalf("foreign agent was changed: %q err=%v", got, err)
	}
	if err := os.Remove(agentTarget); err != nil {
		t.Fatal(err)
	}
	if applyErr := adapter.ApplyProjections(context.Background(), actions); applyErr != nil {
		t.Fatal(applyErr)
	}
	records := make([]OwnershipRecord, 0, len(missing.Projections))
	for _, projection := range missing.Projections {
		switch projection.Action.Kind {
		case ActionSkillTree:
			records = append(records, compositeOwnershipRecord(t, projection, "addy"))
		case ActionAgentFile:
			records = append(records, OwnershipRecord{
				StateOwner: "capabilitypack", ContributorID: "addy", Contributors: []string{"addy"},
				ID: projection.ID, Kind: string(ActionAgentFile), Target: projection.Action.Target,
				Fingerprint: projection.DesiredFingerprint, DeletionAuthorized: true,
			})
		}
	}
	ownership = NewOwnershipSnapshot(records...)
	installed, err := adapter.InspectSurface(context.Background(), lifecycle.SurfaceTransition{ObservedAt: testObservedAt, Desired: p})
	if err != nil {
		t.Fatal(err)
	}
	evidence := make([]RuntimeEvidence, 0, len(installed.Projections))
	for _, projection := range installed.Projections {
		if projection.ObservedFingerprint != projection.DesiredFingerprint {
			t.Fatalf("projection did not verify: %#v", projection)
		}
		evidence = append(evidence, NewRuntimeEvidence(p, projection, "2.1.203", auth, "loading"))
	}
	ready, err := adapter.WithRuntimeEvidence(staticRuntimeEvidence(evidence)).InspectSurface(context.Background(), lifecycle.SurfaceTransition{ObservedAt: testObservedAt, Desired: p})
	if err != nil {
		t.Fatal(err)
	}
	if !ready.Readiness.Authorized || !ready.Readiness.Usable || len(ready.Readiness.OptionalAuthorities) != 2 {
		t.Fatalf("ready inspection = %#v", ready.Readiness)
	}
	agentPath := filepath.Join(layout.AgentsDir, "addy-code-reviewer.md")
	agentBytes, err := os.ReadFile(agentPath)
	if err != nil || !bytes.Contains(agentBytes, []byte("tools: Bash, Glob, Grep, Read")) || bytes.Contains(agentBytes, []byte("\npermissions:")) {
		t.Fatalf("installed agent = %q err=%v", agentBytes, err)
	}

	removal, err := adapter.InspectSurface(context.Background(), lifecycle.SurfaceTransition{ObservedAt: testObservedAt, Prior: p})
	if err != nil {
		t.Fatal(err)
	}
	removalActions := make([]lifecycle.ProjectionAction, 0, len(removal.Projections))
	for _, projection := range removal.Projections {
		if projection.Goal != lifecycle.ProjectionAbsent {
			t.Fatalf("removal projection = %#v", projection)
		}
		removalActions = append(removalActions, projection.Action)
	}
	if applyErr := adapter.ApplyProjections(context.Background(), removalActions); applyErr != nil {
		t.Fatal(applyErr)
	}
	for _, target := range []string{agentPath, filepath.Join(layout.SkillsDir, "using-agent-skills")} {
		if _, err := os.Stat(target); !os.IsNotExist(err) {
			t.Fatalf("owned target was not removed: %s err=%v", target, err)
		}
	}
}

func codeReviewerAuthority() *pack.AgentAuthority {
	return &pack.AgentAuthority{PermissionMode: "default", Authorities: []pack.AuthorityRecord{
		{Portable: "browser", Declarations: []string{"optional-mode:browser-network:browser", "tool:browser"}, Outcome: "fallback", ClaudeTools: []string{}, Fallback: "static evidence-only analysis"},
		{Portable: "commit", Declarations: []string{"optional-mode:privileged-shipping:commit"}, Outcome: "guarded", ClaudeTools: []string{"Bash"}, Fallback: "none"},
		{Portable: "deploy", Declarations: []string{"optional-mode:privileged-shipping:deploy"}, Outcome: "guarded", ClaudeTools: []string{"Bash"}, Fallback: "none"},
		{Portable: "filesystem", Declarations: []string{"permission:filesystem"}, Outcome: "native", ClaudeTools: []string{"Glob", "Grep", "Read"}, Fallback: "none"},
		{Portable: "network", Declarations: []string{"optional-mode:browser-network:network"}, Outcome: "fallback", ClaudeTools: []string{}, Fallback: "static evidence-only analysis"},
		{Portable: "package-manager", Declarations: []string{"optional-mode:package-tools:package-manager"}, Outcome: "native", ClaudeTools: []string{"Bash"}, Fallback: "report commands without running them"},
		{Portable: "process", Declarations: []string{"optional-mode:package-tools:process", "permission:process"}, Outcome: "native", ClaudeTools: []string{"Bash"}, Fallback: "report commands without running them"},
		{Portable: "subagent", Declarations: []string{"optional-mode:specialist-fanout:subagent"}, Outcome: "fallback", ClaudeTools: []string{}, Fallback: "sequential single-agent analysis"},
	}}
}
