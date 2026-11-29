package cli

import "github.com/yersonargotev/packy/internal/failurecode"

// classify gives err code, the code of the step that failed, when err
// declares none.
func classify(err error, code failurecode.Code) error {
	if err == nil || failurecode.Of(err) != failurecode.Unclassified {
		return err
	}
	return failurecode.Wrap(code, err)
}

// failureObject is the Failure Report error object of err.
func failureObject(err error) *failurecode.Error {
	problem := failurecode.For(err)
	return &problem
}
