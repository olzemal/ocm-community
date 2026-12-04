package main

import (
	"bytes"
	"encoding/json"
	"os"
	"testing"

	"github.com/stretchr/testify/require"
	"ocm.software/open-component-model/bindings/go/blob/filesystem"
	constructor "ocm.software/open-component-model/bindings/go/constructor/spec/v1"
	"ocm.software/open-component-model/bindings/go/ctf"
	"ocm.software/open-component-model/bindings/go/descriptor/normalisation/algorithms"
	descriptor "ocm.software/open-component-model/bindings/go/descriptor/runtime"
	"ocm.software/open-component-model/bindings/go/oci"
	ocictf "ocm.software/open-component-model/bindings/go/oci/ctf"
	"sigs.k8s.io/yaml"

	"github.com/open-component-model/community/ocm-kit/compver"
	"github.com/open-component-model/community/ocm-kit/contract"
)

func readContractConstructor(t *testing.T, name string) descriptor.Component {
	t.Helper()
	data, err := os.ReadFile("../../test/fixtures/contracts/" + name + "/component-constructor.yaml")
	require.NoError(t, err)
	require.NoError(t, constructor.ValidateRawYAML(data))
	var component constructor.Component
	require.NoError(t, yaml.UnmarshalStrict(data, &component))
	return constructor.ConvertToRuntimeComponent(component)
}

func writeContractsCTF(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	fs, err := filesystem.NewFS(dir, os.O_RDWR)
	require.NoError(t, err)
	repo, err := oci.NewRepository(ocictf.WithCTF(ocictf.NewFromCTF(ctf.NewFileSystemCTF(fs))), oci.WithTempDir(t.TempDir()))
	require.NoError(t, err)
	add := func(component descriptor.Component) {
		t.Helper()
		require.NoError(t, repo.AddComponentVersion(t.Context(), &descriptor.Descriptor{
			Meta:      descriptor.Meta{Version: "v2"},
			Component: component,
		}))
	}
	for _, name := range []string{"application", "cert-manager", "database-provider"} {
		add(readContractConstructor(t, name))
	}

	mixed := readContractConstructor(t, "application")
	mixed.Name = "example.org/contract-application-unverifiable"
	c, err := contract.GetContract(&descriptor.Descriptor{Component: mixed})
	require.NoError(t, err)
	c.Requires.Kubernetes = &contract.KubernetesRequirement{Version: ">=99.0.0"}
	c.Requires.Cluster = &contract.ClusterRequirement{CPU: "1000000"}
	c.Requires.Nodes = []contract.NodeRequirement{{Count: 999, CPU: "128", Memory: "16Ti"}}
	// SetValue marshals objects to YAML; descriptor encoding needs raw JSON.
	value, err := json.Marshal(c)
	require.NoError(t, err)
	require.NoError(t, mixed.Labels[0].SetValue(value))
	add(mixed)

	add(descriptor.Component{
		Name:     "example.org/contract-without-contract",
		Version:  "1.0.0",
		Provider: descriptor.Provider{Name: "example.org"},
	})
	return dir
}

func TestContractCLI(t *testing.T) {
	repository := "ctf::" + writeContractsCTF(t)
	ref := func(name string) string { return repository + "//example.org/contract-" + name + ":1.0.0" }
	application, certManager := ref("application"), ref("cert-manager")
	databaseProvider := ref("database-provider")
	for _, name := range []string{"application", "cert-manager"} {
		t.Run("show YAML/"+name, func(t *testing.T) {
			out, err := executeCommand(t, "contract", "show", ref(name))
			require.NoError(t, err)
			expected := readContractConstructor(t, name).Labels[0].Value
			require.YAMLEq(t, string(expected), out)
		})
	}
	t.Run("contract label participates in the component digest", func(t *testing.T) {
		opened, err := compver.Open(t.Context(), application)
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, opened.Close()) })

		digest, err := algorithms.Digest(opened.Descriptor, algorithms.Default, "SHA-256")
		require.NoError(t, err)

		label := &opened.Descriptor.Component.Labels[0]
		label.Value = bytes.Replace(label.Value, []byte(`"example.org/application"`), []byte(`"example.org/application-changed"`), 1)
		require.ErrorIs(t, algorithms.Verify(opened.Descriptor, *digest), algorithms.ErrDigestMismatch)
	})
	t.Run("resolve reports catalog results as YAML", func(t *testing.T) {
		out, err := executeCommand(t, "contract", "resolve", ref("application-unverifiable"),
			"--against", certManager, "--against", databaseProvider, "-o", "yaml")
		require.NoError(t, err)
		var result struct {
			Satisfied  []json.RawMessage `json:"satisfied"`
			Unverified []struct {
				Kind string `json:"kind"`
			} `json:"unverified"`
			Missing []json.RawMessage `json:"missing"`
			Errors  []json.RawMessage `json:"errors"`
		}
		require.NoError(t, yaml.Unmarshal([]byte(out), &result))
		require.Len(t, result.Satisfied, 5)
		require.Len(t, result.Unverified, 3)
		require.ElementsMatch(t, []string{"kubernetes", "cluster", "nodes"}, []string{
			result.Unverified[0].Kind, result.Unverified[1].Kind, result.Unverified[2].Kind,
		})
		require.Empty(t, result.Missing)
		require.Empty(t, result.Errors)
		require.Contains(t, out, "component:"+certManager)
		require.Contains(t, out, "component:"+databaseProvider)
	})
	t.Run("verify reports mixed outcomes in text", func(t *testing.T) {
		out, err := executeCommand(t, "contract", "verify", ref("application-unverifiable"), "--against", certManager)
		require.NoError(t, err)
		require.Contains(t, out, "3 satisfied, 2 missing, 3 unverified, 0 probe errors.")
		require.Contains(t, out, "[OK]")
		require.Contains(t, out, "[MISSING]")
		require.Contains(t, out, "[UNVERIFIED]")
	})
	t.Run("missing contract is an error", func(t *testing.T) {
		out, err := executeCommand(t, "contract", "show", ref("without-contract"))
		require.Empty(t, out)
		require.ErrorIs(t, err, contract.ErrNotFound)
	})
	t.Run("verify requires a provider", func(t *testing.T) {
		_, err := executeCommand(t, "contract", "verify", application)
		require.ErrorContains(t, err, "supply --against")
	})
}
