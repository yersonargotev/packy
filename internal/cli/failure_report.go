package cli

import "github.com/yersonargotev/packy/internal/failurecode"

// familyFailure describes err for a family Failure Report: the code err
// declares, or fallback, the code of the failed step, when it declares none.
func familyFailure(err error, fallback failurecode.Code) *failurecode.Error {
	problem := failurecode.For(err)
	if problem.Code == failurecode.Unclassified {
		problem.Code = fallback
	}
	return &problem
}
