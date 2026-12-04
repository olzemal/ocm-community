// Package contract discovers and evaluates declarative OCM component contracts.
package contract

import (
	"bytes"
	"errors"
	"fmt"
	"io"

	yamlv3 "go.yaml.in/yaml/v3"
	descriptor "ocm.software/open-component-model/bindings/go/descriptor/runtime"
	"sigs.k8s.io/yaml"
)

// Parse accepts exactly one YAML document and rejects unknown or duplicate fields.
func Parse(data []byte) (*ComponentContract, error) {
	// Check the document count separately: UnmarshalStrict reads only one
	// document. Decode a node here so field names come solely from JSON tags below.
	decoder := yamlv3.NewDecoder(bytes.NewReader(data))
	if err := decoder.Decode(new(yamlv3.Node)); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidYAML, err)
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%w: expected a single document", ErrInvalidYAML)
	}
	var c ComponentContract
	if err := yaml.UnmarshalStrict(data, &c); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidYAML, err)
	}
	if err := c.Validate(); err != nil {
		return nil, err
	}
	return &c, nil
}

// GetContract parses the signable component contract label from desc.
// It does not verify component signatures.
func GetContract(desc *descriptor.Descriptor) (*ComponentContract, error) {
	if desc == nil {
		return nil, errors.New("component descriptor must not be nil")
	}
	var found *descriptor.Label
	for i := range desc.Component.Labels {
		label := &desc.Component.Labels[i]
		if label.Name != LabelName {
			continue
		}
		if found != nil {
			return nil, ErrMultipleContracts
		}
		found = label
	}
	if found == nil {
		return nil, ErrNotFound
	}
	if found.Version != "" && found.Version != APIVersion {
		return nil, fmt.Errorf("%w: contract label version %q, support %q", ErrUnsupportedAPIVersion, found.Version, APIVersion)
	}
	if !found.Signing {
		return nil, ErrUnsignedContract
	}
	value := bytes.TrimSpace(found.Value)
	if len(value) == 0 || value[0] != '{' {
		return nil, fmt.Errorf("%w: contract label value must be an object", ErrInvalidYAML)
	}
	c, err := Parse(value)
	if err != nil {
		return nil, fmt.Errorf("parse component contract label: %w", err)
	}
	return c, nil
}
