package lifecycle

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/yersonargotev/packy/internal/pack"
	"github.com/yersonargotev/packy/internal/receipt"
)

func TestEveryPlanBlockerSetsRemediation(t *testing.T) {
	var files []string
	for _, pattern := range []string{"*.go", "../pack/*.go", "../readiness/*.go", "../receipt/*.go"} {
		matches, err := filepath.Glob(pattern)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, matches...)
	}
	fset := token.NewFileSet()
	sites := 0
	var parsedFiles []*ast.File
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		source, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		parsed, err := parser.ParseFile(fset, name, source, 0)
		if err != nil {
			t.Fatal(err)
		}
		parsedFiles = append(parsedFiles, parsed)
	}
	emptyConstants := emptyStringConstants(parsedFiles)
	for _, parsed := range parsedFiles {
		for _, literal := range planBlockerLiterals(parsed) {
			sites++
			if remediation := planBlockerRemediation(literal); remediation == nil || isEmptyString(remediation, emptyConstants) {
				t.Errorf("%s: PlanBlocker leaves Remediation empty", fset.Position(literal.Pos()))
			}
		}
	}
	if sites < 10 {
		t.Fatalf("found %d PlanBlocker creation sites; the scan no longer sees them", sites)
	}
}

func isPlanBlockerType(expr ast.Expr) bool {
	if selector, ok := expr.(*ast.SelectorExpr); ok {
		qualifier, ok := selector.X.(*ast.Ident)
		return ok && qualifier.Name == "pack" && selector.Sel.Name == "PlanBlocker"
	}
	ident, ok := expr.(*ast.Ident)
	return ok && ident.Name == "PlanBlocker"
}

func planBlockerLiterals(file *ast.File) []*ast.CompositeLit {
	var literals []*ast.CompositeLit
	ast.Inspect(file, func(node ast.Node) bool {
		literal, ok := node.(*ast.CompositeLit)
		if !ok {
			return true
		}
		if isPlanBlockerType(literal.Type) && len(literal.Elts) > 0 {
			literals = append(literals, literal)
		}
		if !holdsPlanBlockers(literal.Type) {
			return true
		}
		for _, element := range literal.Elts {
			if keyed, ok := element.(*ast.KeyValueExpr); ok {
				element = keyed.Value
			}
			if elided, ok := element.(*ast.CompositeLit); ok && elided.Type == nil {
				literals = append(literals, elided)
			}
		}
		return true
	})
	return literals
}

func holdsPlanBlockers(expr ast.Expr) bool {
	switch container := expr.(type) {
	case *ast.ArrayType:
		return isPlanBlockerType(container.Elt)
	case *ast.MapType:
		return isPlanBlockerType(container.Value)
	}
	return false
}

func emptyStringConstants(files []*ast.File) map[string]bool {
	constants := map[string]bool{}
	for _, file := range files {
		for _, declaration := range file.Decls {
			general, ok := declaration.(*ast.GenDecl)
			if !ok || general.Tok != token.CONST {
				continue
			}
			for _, spec := range general.Specs {
				value := spec.(*ast.ValueSpec)
				for i, name := range value.Names {
					if i < len(value.Values) && isEmptyString(value.Values[i], nil) {
						constants[name.Name] = true
					}
				}
			}
		}
	}
	return constants
}

func planBlockerRemediation(literal *ast.CompositeLit) ast.Expr {
	for _, element := range literal.Elts {
		keyed, ok := element.(*ast.KeyValueExpr)
		if !ok {
			if len(literal.Elts) == 4 {
				return literal.Elts[3]
			}
			return nil
		}
		if key, ok := keyed.Key.(*ast.Ident); ok && key.Name == "Remediation" {
			return keyed.Value
		}
	}
	return nil
}

func isEmptyString(expr ast.Expr, emptyConstants map[string]bool) bool {
	switch value := expr.(type) {
	case *ast.BasicLit:
		return value.Kind == token.STRING && (value.Value == "\"\"" || value.Value == "``")
	case *ast.Ident:
		return emptyConstants[value.Name]
	case *ast.ParenExpr:
		return isEmptyString(value.X, emptyConstants)
	case *ast.BinaryExpr:
		return value.Op == token.ADD && isEmptyString(value.X, emptyConstants) && isEmptyString(value.Y, emptyConstants)
	case *ast.CallExpr:
		selector, ok := value.Fun.(*ast.SelectorExpr)
		if !ok || len(value.Args) != 1 {
			return false
		}
		pkg, ok := selector.X.(*ast.Ident)
		return ok && pkg.Name == "fmt" && selector.Sel.Name == "Sprintf" && isEmptyString(value.Args[0], emptyConstants)
	}
	return false
}

func TestIssue1020NeverActivatedDeactivationPointsAtThePreservedPaths(t *testing.T) {
	p := pack.Pack{ID: "app", Version: "1.0.0", Surfaces: []pack.Surface{pack.SurfaceAgents}, Resources: []pack.Resource{{Kind: "skill", ID: "guide", Source: "guide", Bindings: testCapabilityBindings("guide")}}}
	state := receipt.ActivationState{SnapshotManaged: true}
	userSkill := ObservedProjection{ID: "skill:guide", Exists: true, ObservedFingerprint: "user", AdapterProvenance: "test-adapter/v1", Action: ProjectionAction{ID: "skill:guide", Target: "/agents/guide", Description: "remove guide", AdapterProvenance: "test-adapter/v1"}}

	deps, _, _ := deactivationFixture([]pack.Pack{p}, state, SurfaceInspection{Revision: "host", Projections: []ObservedProjection{userSkill}})
	plan, err := PreviewDeactivate(context.Background(), deps, DeactivationRequest{PackID: "app", Surface: pack.SurfaceAgents})
	if err != nil {
		t.Fatal(err)
	}
	want := []pack.PlanBlocker{
		{Kind: pack.BlockerOwnership, Subject: "app", Detail: "inactive pack app has partial, drifted, or residual state; preserved it", Remediation: "resolve the preserved paths this plan reports, then deactivate again"},
		{Kind: pack.BlockerOwnership, Subject: "skill:guide", Detail: "preserved skill:guide because it is drifted, ambiguous, unmanaged, or ownership no longer matches", Remediation: "move or remove /agents/guide, then deactivate again"},
	}
	if blockers := plan.Blockers(); !reflect.DeepEqual(blockers, want) {
		t.Fatalf("deactivation blockers = %+v, want %+v", blockers, want)
	}

	removed := userSkill
	removed.Exists = false
	removed.ObservedFingerprint = ""
	deps, _, _ = deactivationFixture([]pack.Pack{p}, state, SurfaceInspection{Revision: "host", Projections: []ObservedProjection{removed}})
	plan, err = PreviewDeactivate(context.Background(), deps, DeactivationRequest{PackID: "app", Surface: pack.SurfaceAgents})
	if err != nil {
		t.Fatal(err)
	}
	if blockers := plan.Blockers(); len(blockers) != 0 || !plan.NoOp() {
		t.Fatalf("after removing the preserved path: blockers = %+v, no-op = %t; want an unblocked no-op", blockers, plan.NoOp())
	}
}

func TestIssue1020TargetCollisionRemediationNamesTheCommandsThatTakeAlias(t *testing.T) {
	p := pack.Pack{ID: "app", Version: "1.0.0", Surfaces: []pack.Surface{pack.SurfaceAgents}, Resources: []pack.Resource{
		{Kind: "skill", ID: "one", Source: "one", Bindings: testCapabilityBindings("shared")},
		{Kind: "skill", ID: "two", Source: "two", Bindings: testCapabilityBindings("shared")},
	}}
	intent := receipt.ActivationIntent{PackID: "app", Version: "1.0.0", Surface: pack.SurfaceAgents, Active: true, Revision: 1, Selection: pack.ResourceSelection{Mode: pack.SelectionAll, Roots: []pack.ResourceIdentity{}}}
	state := receipt.ActivationState{Intent: intent, Intents: []receipt.ActivationIntent{intent}, SnapshotManaged: true}
	projection := func(id string) ObservedProjection {
		return ObservedProjection{ID: id, Exists: true, ObservedFingerprint: "exact", AdapterProvenance: "test-adapter/v1", Action: ProjectionAction{ID: id, Target: "/agents/shared", Description: "remove " + id, AdapterProvenance: "test-adapter/v1"}}
	}
	deps, _, _ := deactivationFixture([]pack.Pack{p}, state, SurfaceInspection{Revision: "host", Projections: []ObservedProjection{projection("skill:one"), projection("skill:two")}})
	plan, err := PreviewDeactivate(context.Background(), deps, DeactivationRequest{PackID: "app", Surface: pack.SurfaceAgents})
	if err != nil {
		t.Fatal(err)
	}
	want := "select only one of skill:one and skill:two, or give one a distinct native name with `packy activate --alias` or `packy update --alias`"
	for _, blocker := range plan.Blockers() {
		if blocker.Kind == pack.BlockerTargetCollision {
			if blocker.Remediation != want {
				t.Fatalf("collision remediation = %q, want %q", blocker.Remediation, want)
			}
			return
		}
	}
	t.Fatalf("deactivation preview has no target collision blocker: %+v", plan.Blockers())
}

func TestIssue1020UpdateBlockersNameUpdateAsTheRetry(t *testing.T) {
	p := pack.Pack{ID: "app", Version: "1.0.0", Surfaces: []pack.Surface{pack.SurfaceAgents}, Resources: []pack.Resource{{Kind: "skill", ID: "guide", Source: "guide", Bindings: testCapabilityBindings("guide")}}}
	intent := receipt.ActivationIntent{PackID: "app", Version: "1.0.0", Surface: pack.SurfaceAgents, Active: true, Revision: 1, Selection: pack.ResourceSelection{Mode: pack.SelectionAll, Roots: []pack.ResourceIdentity{}}}
	other := receipt.ProjectionOwnership{ID: "surface:agents:skill:guide", ProjectionID: "skill:guide", Target: "/agents/guide", Fingerprint: "exact", PackID: "other", Surface: pack.SurfaceAgents}
	for _, tc := range []struct {
		name, observed, remediation string
		ownership                   []receipt.ProjectionOwnership
	}{
		{name: "unmanaged", observed: "user", remediation: "keep the existing content and install skill:guide as app-guide: run `packy update app --surface agents --alias skill:guide=app-guide`"},
		{name: "interrupted", observed: "exact", remediation: "if an interrupted Apply left it, move or remove /agents/guide and update again"},
		{name: "owned by another Pack", observed: "exact", ownership: []receipt.ProjectionOwnership{other}, remediation: "keep the existing content and install skill:guide as app-guide: run `packy update app --surface agents --alias skill:guide=app-guide`"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := receipt.ActivationState{Intent: intent, Intents: []receipt.ActivationIntent{intent}, Ownership: tc.ownership, SnapshotManaged: true}
			projection := ObservedProjection{ID: "skill:guide", Exists: true, ObservedFingerprint: tc.observed, DesiredFingerprint: "exact", AdapterProvenance: "test-adapter/v1", Action: ProjectionAction{ID: "skill:guide", Target: "/agents/guide", Description: "install guide", AdapterProvenance: "test-adapter/v1"}}
			deps, _, _ := updateFixture([]pack.Pack{p}, state, SurfaceInspection{Revision: "host", Projections: []ObservedProjection{projection}})
			plan, err := PreviewUpdate(context.Background(), deps, UpdateRequest{PackID: "app", Surface: pack.SurfaceAgents})
			if err != nil {
				t.Fatal(err)
			}
			if blockers := plan.Blockers(); len(blockers) != 1 || blockers[0].Remediation != tc.remediation {
				t.Fatalf("update blockers = %+v, want one with remediation %q", blockers, tc.remediation)
			}
		})
	}
}
