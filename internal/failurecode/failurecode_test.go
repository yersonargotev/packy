package failurecode

import (
	"errors"
	"fmt"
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
