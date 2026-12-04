package contract

import "errors"

var (
	// ErrNotFound indicates that no component contract label was found.
	ErrNotFound = errors.New("component contract label not found")
	// ErrUnsupportedAPIVersion indicates an unsupported schema version.
	ErrUnsupportedAPIVersion = errors.New("unsupported component contract apiVersion")
	// ErrProbeNotApplicable indicates a requirement kind the probe does not handle.
	ErrProbeNotApplicable = errors.New("probe does not evaluate this requirement kind")
	// ErrInvalidYAML indicates malformed YAML, unknown fields, or multiple documents.
	ErrInvalidYAML = errors.New("invalid contract YAML")
	// ErrNilContract indicates that a contract was required but not supplied.
	ErrNilContract = errors.New("contract must not be nil")
	// ErrMultipleContracts indicates more than one component contract label.
	ErrMultipleContracts = errors.New("component has multiple contract labels")
	// ErrUnsignedContract indicates the contract label is excluded from signing.
	ErrUnsignedContract = errors.New("component contract label must set signing: true")
	// ErrNoProbes indicates that verification was requested without probes.
	ErrNoProbes = errors.New("at least one probe is required")
	// ErrNilProbe indicates a nil entry in the supplied probes.
	ErrNilProbe = errors.New("probe must not be nil")
	// ErrProviderReferenceRequired indicates a provider without a component reference.
	ErrProviderReferenceRequired = errors.New("catalog provider reference must not be empty")
	// ErrInvalidRequirementDetail indicates details inconsistent with the requirement kind.
	ErrInvalidRequirementDetail = errors.New("unexpected requirement detail")
)
