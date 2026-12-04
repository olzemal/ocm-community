package contract

import (
	"encoding/json"
	"encoding/json/jsontext"
	"os"
	"strings"
	"testing"

	"github.com/go-playground/validator/v10"
	"github.com/stretchr/testify/require"
	constructor "ocm.software/open-component-model/bindings/go/constructor/spec/v1"
	descriptor "ocm.software/open-component-model/bindings/go/descriptor/runtime"
	"sigs.k8s.io/yaml"
)

func TestParse(t *testing.T) {
	c, err := Parse(fixture(t, "application"))
	require.NoError(t, err)
	require.Empty(t, c.Requires.Nodes)
	require.Len(t, c.Requires.APIs, 3)
	require.Equal(t, "cert-manager.io/controller", c.Requires.Features[0].Capability)
	require.Equal(t, Endpoint{
		Name:     "web",
		Port:     443,
		Protocol: "HTTPS",
	}, c.Provides.Features[0].Endpoints[0])
	for _, marshal := range []func(any) ([]byte, error){json.Marshal, yaml.Marshal} {
		data, err := marshal(c)
		require.NoError(t, err)
		roundTrip, err := Parse(data)
		require.NoError(t, err)
		require.Equal(t, c, roundTrip)
	}

	base := string(marshalYAML(t, validContract()))
	for _, tc := range []struct {
		name    string
		input   string
		wantErr error
	}{
		{
			name:    "duplicate field",
			input:   base + "kind: Wrong\n",
			wantErr: ErrInvalidYAML,
		},
		{
			name:    "multiple documents",
			input:   base + "---\n" + base,
			wantErr: ErrInvalidYAML,
		},
		{
			name:    "unknown field",
			input:   base + "unknown: true\n",
			wantErr: ErrInvalidYAML,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse([]byte(tc.input))
			require.ErrorIs(t, err, tc.wantErr)
		})
	}
	_, err = Parse(marshalYAML(t, map[string]any{"apiVersion": APIVersion}))
	requireValidationFields(t, err, map[string]string{"kind": "eq"})

	for _, apiVersion := range []string{"", "v2"} {
		_, err := Parse(marshalYAML(t, map[string]any{"apiVersion": apiVersion, "kind": Kind}))
		require.ErrorIs(t, err, ErrUnsupportedAPIVersion)
	}
	coreAPI := validContract()
	coreAPI.Requires.APIs = []APIRequirement{
		{
			Group:    "",
			Kind:     "ConfigMap",
			Versions: []string{"v1"},
		},
	}
	data := marshalYAML(t, coreAPI)
	require.NotContains(t, string(data), "provides:")
	_, err = Parse(data)
	require.NoError(t, err)
}

// Built-in field rules are covered by validator; these cases exercise our
// custom rules and their registration on contract fields.
func TestCustomValidation(t *testing.T) {
	for _, tc := range []struct {
		name     string
		requires Requires
		field    string
		rule     string
	}{
		{
			name: "invalid Kubernetes version constraint",
			requires: Requires{
				Kubernetes: &KubernetesRequirement{
					Version: "latest",
				},
			},
			field: "requires.kubernetes.version",
			rule:  "semver_constraint",
		},
		{
			name: "nonpositive CPU quantity",
			requires: Requires{
				Cluster: &ClusterRequirement{
					CPU: "0",
				},
			},
			field: "requires.cluster.cpu",
			rule:  "positive_quantity",
		},
		{
			name: "invalid memory quantity",
			requires: Requires{
				Cluster: &ClusterRequirement{
					Memory: "many",
				},
			},
			field: "requires.cluster.memory",
			rule:  "positive_quantity",
		},
		{
			name: "invalid device resource name",
			requires: Requires{
				Cluster: &ClusterRequirement{
					Devices: []DeviceRequirement{
						{
							Resource: "bad name",
							Count:    1,
						},
					},
				},
			},
			field: "requires.cluster.devices[0].resource",
			rule:  "qualified_name",
		},
		{
			name: "invalid cluster label key",
			requires: Requires{
				Cluster: &ClusterRequirement{
					Labels: map[string]string{"bad key": "worker"},
				},
			},
			field: "requires.cluster.labels[bad key]",
			rule:  "qualified_name",
		},
		{
			name: "invalid node label value",
			requires: Requires{
				Nodes: []NodeRequirement{
					{
						Labels: map[string]string{"role": "bad value"},
					},
				},
			},
			field: "requires.nodes[0].labels[role]",
			rule:  "label_value",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := validContract()
			c.Requires = tc.requires
			requireValidationFields(t, c.Validate(), map[string]string{tc.field: tc.rule})
		})
	}
}

func TestClusterSchema(t *testing.T) {
	c := validContract()
	c.Requires = Requires{
		Kubernetes: &KubernetesRequirement{
			Version: ">=1.27.0, <1.31.0",
		},
		Cluster: &ClusterRequirement{
			CPU:    "32",
			Memory: "128Gi",
			Devices: []DeviceRequirement{
				{
					Resource: "nvidia.com/gpu",
					Count:    4,
				},
			},
			Labels: map[string]string{"node-role.kubernetes.io/worker": ""},
		},
		Nodes: []NodeRequirement{
			{
				Count:  2,
				CPU:    "500m",
				Memory: "16Gi",
			},
		},
	}
	for _, marshal := range []func(any) ([]byte, error){json.Marshal, yaml.Marshal} {
		data, err := marshal(c)
		require.NoError(t, err)
		parsed, err := Parse(data)
		require.NoError(t, err)
		require.Equal(t, c, parsed)
	}
}

func TestGetContract(t *testing.T) {
	label := descriptor.Label{Name: LabelName, Version: APIVersion, Signing: true, Value: fixture(t, "application")}
	withLabels := func(labels ...descriptor.Label) *descriptor.Descriptor {
		d := &descriptor.Descriptor{}
		d.Component.Labels = labels
		return d
	}
	withValue := func(value string) *descriptor.Descriptor {
		l := label
		l.Value = jsontext.Value(value)
		return withLabels(l)
	}

	implicit := label
	implicit.Version = ""
	for _, tt := range []struct {
		name   string
		labels []descriptor.Label
	}{
		{"explicit v1 among unrelated labels", []descriptor.Label{{Name: "another-label"}, label}},
		{"implicit v1", []descriptor.Label{implicit}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c, err := GetContract(withLabels(tt.labels...))
			require.NoError(t, err)
			require.Equal(t, "cert-manager.io/controller", c.Requires.Features[0].Capability)
		})
	}

	t.Run("nil descriptor", func(t *testing.T) {
		_, err := GetContract(nil)
		require.EqualError(t, err, "component descriptor must not be nil")
	})

	future := label
	future.Version = "v2"
	unsigned := label
	unsigned.Signing = false
	for _, tt := range []struct {
		name string
		desc *descriptor.Descriptor
		want error
	}{
		{"no label", withLabels(), ErrNotFound},
		{"mixed label versions", withLabels(future, label), ErrMultipleContracts},
		{"unsupported label version", withLabels(future), ErrUnsupportedAPIVersion},
		{"missing payload version", withValue(`{"kind":"ComponentContract"}`), ErrUnsupportedAPIVersion},
		{"unsigned label", withLabels(unsigned), ErrUnsignedContract},
		{"missing value", withValue(""), ErrInvalidYAML},
		{"string value", withValue(`"apiVersion: v1\nkind: ComponentContract"`), ErrInvalidYAML},
		{"duplicate field", withValue(`{"apiVersion":"v1","kind":"ComponentContract","kind":"ComponentContract"}`), ErrInvalidYAML},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := GetContract(tt.desc)
			require.ErrorIs(t, err, tt.want)
		})
	}

	t.Run("invalid typed content", func(t *testing.T) {
		d := withValue(`{"apiVersion":"v1","kind":"ComponentContract","requires":{"cluster":{"cpu":"0"}}}`)
		_, err := GetContract(d)
		requireValidationFields(t, err, map[string]string{"requires.cluster.cpu": "positive_quantity"})
	})
}

func TestValidationReportsNestedFields(t *testing.T) {
	c := validContract()
	c.Requires.Nodes = []NodeRequirement{
		{},
		{
			CPU: "many",
		},
	}
	c.Provides.Features = []FeatureDeclaration{
		{
			Capability: "valid",
		},
		{
			Capability: " ",
		},
	}
	err := c.Validate()
	requireValidationFields(t, err, map[string]string{
		"requires.nodes[1].cpu":           "positive_quantity",
		"provides.features[1].capability": "notblank",
	})
}

func TestValidationAllowsDescriptiveEndpoints(t *testing.T) {
	c := validContract()
	c.Provides.Features = []FeatureDeclaration{
		{
			Capability: "example.org/api",
			Endpoints:  []Endpoint{{}},
		},
	}
	require.NoError(t, c.Validate())
}

func validContract() *ComponentContract {
	return &ComponentContract{
		APIVersion: APIVersion,
		Kind:       Kind,
	}
}

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile("../test/fixtures/contracts/" + name + "/component-constructor.yaml")
	require.NoError(t, err)
	var component constructor.Component
	require.NoError(t, yaml.UnmarshalStrict(data, &component))
	for _, label := range component.Labels {
		if label.Name == LabelName {
			return label.Value
		}
	}
	t.Fatalf("constructor %q has no %s label", name, LabelName)
	return nil
}

func marshalYAML(t *testing.T, value any) []byte {
	t.Helper()
	data, err := yaml.Marshal(value)
	require.NoError(t, err)
	return data
}

func requireValidationFields(t *testing.T, err error, expected map[string]string) {
	t.Helper()
	var fields validator.ValidationErrors
	require.ErrorAs(t, err, &fields)
	actual := make(map[string]string, len(fields))
	for _, field := range fields {
		actual[strings.TrimPrefix(field.Namespace(), "ComponentContract.")] = field.Tag()
	}
	require.Equal(t, expected, actual)
}
