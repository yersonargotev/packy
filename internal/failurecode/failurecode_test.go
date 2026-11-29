package failurecode

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"strconv"
	"testing"
)

type planError struct{}

func (planError) Error() string     { return "plan is blocked" }
func (planError) FailureCode() Code { return PlanBlocked }

func TestOfReadsTheFirstDeclaredCodeInTheErrorTree(t *testing.T) {
	cause := errors.New("cause")
	for name, test := range map[string]struct {
		err  error
		want Code
	}{
		"undeclared":         {errors.New("io"), Unclassified},
		"error object":       {Error{Code: UnknownPack, Message: "unknown"}, UnknownPack},
		"domain type":        {fmt.Errorf("preview: %w", planError{}), PlanBlocked},
		"wrapped":            {Wrap(UsageError, cause), UsageError},
		"outermost declared": {Wrap(UsageError, Error{Code: UnknownPack, Message: "unknown"}), UsageError},
		"joined":             {errors.Join(cause, planError{}), PlanBlocked},
	} {
		t.Run(name, func(t *testing.T) {
			if got := Of(test.err); got != test.want {
				t.Fatalf("Of() = %q, want %q", got, test.want)
			}
		})
	}
}

func TestWrapKeepsMessageAndChain(t *testing.T) {
	cause := errors.New("unknown flag: --bogus")
	err := Wrap(UsageError, cause)
	if err.Error() != cause.Error() || !errors.Is(err, cause) {
		t.Fatalf("Wrap() = %v", err)
	}
	if got := For(err); got != (Error{Code: UsageError, Message: cause.Error()}) {
		t.Fatalf("For() = %#v", got)
	}
}

func TestCodesAreUniqueAndEndWithUnclassified(t *testing.T) {
	codes := Codes()
	seen := map[Code]bool{}
	for _, code := range codes {
		if code == "" || seen[code] {
			t.Fatalf("invalid or duplicate code %q", code)
		}
		seen[code] = true
	}
	if codes[len(codes)-1] != Unclassified {
		t.Fatalf("last code = %q", codes[len(codes)-1])
	}
}

func TestCodesListsEveryCodeConstantOnce(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "failurecode.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	listed := map[Code]int{}
	for _, code := range Codes() {
		listed[code]++
	}
	declared := 0
	for _, declaration := range file.Decls {
		group, ok := declaration.(*ast.GenDecl)
		if !ok || group.Tok != token.CONST {
			continue
		}
		for _, spec := range group.Specs {
			value := spec.(*ast.ValueSpec)
			if typ, ok := value.Type.(*ast.Ident); !ok || typ.Name != "Code" {
				continue
			}
			for i, name := range value.Names {
				literal, err := strconv.Unquote(value.Values[i].(*ast.BasicLit).Value)
				if err != nil {
					t.Fatal(err)
				}
				declared++
				if count := listed[Code(literal)]; count != 1 {
					t.Errorf("Codes() lists %s %d times, want once", name.Name, count)
				}
			}
		}
	}
	if declared == 0 || declared != len(Codes()) {
		t.Errorf("Codes() lists %d codes, failurecode.go declares %d", len(Codes()), declared)
	}
}
