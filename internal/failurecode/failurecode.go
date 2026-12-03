// Package failurecode owns the closed vocabulary of stable error codes that
// every Failure Report carries. Domain packages declare the code of their
// errors; command adapters read it with Of.
package failurecode

import "errors"

type Code string

const (
	UsageError                Code = "usage_error"
	InvalidArguments          Code = "invalid_arguments"
	InvalidIdentity           Code = "invalid_identity"
	UnsupportedSurface        Code = "unsupported_surface"
	UnknownPack               Code = "unknown_pack"
	AmbiguousPack             Code = "ambiguous_pack"
	NotInstalled              Code = "not_installed"
	RequirementUnmet          Code = "requirement_unmet"
	UnknownSkill              Code = "unknown_skill"
	UnknownResource           Code = "unknown_resource"
	IncompatibleResource      Code = "incompatible_resource"
	UnknownCatalog            Code = "unknown_catalog"
	CatalogUnavailable        Code = "catalog_unavailable"
	SnapshotUnavailable       Code = "snapshot_unavailable"
	CatalogRegistrationFailed Code = "catalog_registration_failed"
	CatalogAcquisitionFailed  Code = "catalog_acquisition_failed"
	GitHubRateLimited         Code = "github_rate_limited"
	CatalogInUse              Code = "catalog_in_use"
	ProjectUnavailable        Code = "project_unavailable"
	ProjectApplyInterrupted   Code = "project_apply_interrupted"
	ProjectRecoveryConflict   Code = "project_recovery_conflict"
	ProjectContractAbsent     Code = "project_contract_absent"
	VerificationFailed        Code = "verification_failed"
	PlanBlocked               Code = "plan_blocked"
	PlanStale                 Code = "plan_stale"
	ApprovalDeclined          Code = "approval_declined"
	PreparationFailed         Code = "preparation_failed"
	ExportFailed              Code = "export_failed"
	OriginSetupFailed         Code = "origin_setup_failed"
	ValidationFailed          Code = "validation_failed"
	BuildFailed               Code = "build_failed"
	TransitionFailed          Code = "transition_failed"
	AssetsInvalid             Code = "assets_invalid"
	TransportFailed           Code = "transport_failed"
	PublicationConflict       Code = "publication_conflict"
	PublicationFailed         Code = "publication_failed"
	Unclassified              Code = "unclassified"
)

// Codes returns the complete vocabulary in its documented order.
func Codes() []Code {
	return []Code{
		UsageError, InvalidArguments, InvalidIdentity, UnsupportedSurface,
		UnknownPack, AmbiguousPack, NotInstalled, RequirementUnmet, UnknownSkill, UnknownResource, IncompatibleResource,
		UnknownCatalog, CatalogUnavailable, SnapshotUnavailable, CatalogRegistrationFailed, CatalogAcquisitionFailed, GitHubRateLimited, CatalogInUse, ProjectUnavailable,
		ProjectApplyInterrupted, ProjectRecoveryConflict, ProjectContractAbsent, VerificationFailed,
		PlanBlocked, PlanStale, ApprovalDeclined, PreparationFailed, ExportFailed,
		OriginSetupFailed, ValidationFailed, BuildFailed, TransitionFailed,
		AssetsInvalid, TransportFailed, PublicationConflict, PublicationFailed,
		Unclassified,
	}
}

// Error is the error object of every Failure Report. A domain package also
// returns it as an error when no richer error type describes the failure.
type Error struct {
	Code    Code   `json:"code"`
	Message string `json:"message"`
}

func (e Error) Error() string     { return e.Message }
func (e Error) FailureCode() Code { return e.Code }

// Wrap returns err with code, keeping its message and its errors.Is/As chain.
func Wrap(code Code, err error) error {
	return wrapped{code: code, err: err}
}

type wrapped struct {
	code Code
	err  error
}

func (e wrapped) Error() string     { return e.err.Error() }
func (e wrapped) Unwrap() error     { return e.err }
func (e wrapped) FailureCode() Code { return e.code }

// Of returns the code of the first error in err's tree that declares one, or
// Unclassified when none does.
func Of(err error) Code {
	var coded interface{ FailureCode() Code }
	if errors.As(err, &coded) {
		return coded.FailureCode()
	}
	return Unclassified
}

func For(err error) Error {
	return Error{Code: Of(err), Message: err.Error()}
}
