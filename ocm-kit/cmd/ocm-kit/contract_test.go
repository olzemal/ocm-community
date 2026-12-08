package main

import (
	"encoding/json"
	"testing"

	"github.com/open-component-model/community/ocm-kit/compver"
	"github.com/open-component-model/community/ocm-kit/contract"
	"github.com/stretchr/testify/require"
	"ocm.software/open-component-model/bindings/go/ctf"
	descriptor "ocm.software/open-component-model/bindings/go/descriptor/runtime"
	"ocm.software/open-component-model/bindings/go/oci"
	ocictf "ocm.software/open-component-model/bindings/go/oci/ctf"
)

func TestContractRequiresProvider(t *testing.T) {
	for _, command := range []string{"verify", "resolve"} {
		t.Run(command, func(t *testing.T) {
			out, err := executeCommand(t, "contract", command, "example.org/application")
			require.ErrorIs(t, err, ErrorMissingFlag)
			require.Empty(t, out)
		})
	}
}

func TestContractShow(t *testing.T) {
	repo, repoURL := newTestOCIRepository(t)
	const name = "example.org/app"
	desc := descriptor.Descriptor{
		Meta: descriptor.Meta{Version: "v2"},
		Component: descriptor.Component{
			Provider:      descriptor.Provider{Name: "example.org"},
			ComponentMeta: descriptor.ComponentMeta{ObjectMeta: descriptor.ObjectMeta{Name: name, Version: "1.0.0"}},
		},
	}
	desc.Component.Labels = []descriptor.Label{
		{Name: contract.RequiresLabelName, Version: "v1", Signing: true, Value: json.RawMessage(`{"features":[{"capability":"example.org/database"}]}`)},
		{Name: contract.ProvidesLabelName, Version: "v1", Signing: true, Value: json.RawMessage(`{"features":[{"capability":"example.org/application"}]}`)},
	}
	require.NoError(t, repo.AddComponentVersion(t.Context(), &desc))
	ref := repoURL + "//" + name

	// 1.0.1 with no labels
	desc.Component.Version = "1.0.1"
	desc.Component.Labels = nil
	require.NoError(t, repo.AddComponentVersion(t.Context(), &desc))

	t.Run("show contract", func(t *testing.T) {
		out, err := executeCommand(t, "contract", "show", ref+":1.0.0")
		require.NoError(t, err)
		require.YAMLEq(t, `
requires:
  features:
    - capability: example.org/database
provides:
  features:
    - capability: example.org/application
`, out)
	})

	t.Run("fails on missing contract labels", func(t *testing.T) {
		out, err := executeCommand(t, "contract", "show", ref+":1.0.1")
		require.ErrorIs(t, err, contract.ErrNotFound)
		require.Empty(t, out)
	})
}

func TestContractAgainst(t *testing.T) {
	repo, repoURL := newTestOCIRepository(t)
	const consumer = "example.org/application"
	const provider = "example.org/provider"
	root := repoURL + "//" + consumer + ":1.0.0"
	requires := contractTestLabel(contract.RequiresLabelName, `{"features":[{"capability":"example.org/cache"},{"capability":"example.org/self"}]}`)
	cache := contractTestLabel(contract.ProvidesLabelName, `{"features":[{"capability":"example.org/cache"}]}`)
	self := contractTestLabel(contract.ProvidesLabelName, `{"features":[{"capability":"example.org/self"}]}`)

	add := func(repo *oci.Repository, name, version string, labels ...descriptor.Label) {
		t.Helper()
		require.NoError(t, repo.AddComponentVersion(t.Context(), &descriptor.Descriptor{
			Meta: descriptor.Meta{Version: "v2"},
			Component: descriptor.Component{
				Provider: descriptor.Provider{Name: "example.org"},
				ComponentMeta: descriptor.ComponentMeta{ObjectMeta: descriptor.ObjectMeta{
					Name: name, Version: version, Labels: labels,
				}},
			},
		}))
	}
	add(repo, consumer, "1.0.0", requires, self)
	add(repo, provider, "1.0.0", cache)
	add(repo, provider, "2.0.0", requires)

	t.Chdir(t.TempDir())
	const path = "./catalog.ctf"
	archive, err := ctf.OpenCTFFromOSPath(path, ctf.O_CREATE|ctf.O_RDWR)
	require.NoError(t, err)
	ctfRepo, err := oci.NewRepository(ocictf.WithCTF(ocictf.NewFromCTF(archive)), oci.WithTempDir(t.TempDir()))
	require.NoError(t, err)
	add(ctfRepo, consumer, "1.0.0", self)
	add(ctfRepo, provider, "1.0.0", cache)
	add(ctfRepo, provider, "2.0.0", contractTestLabel(contract.ProvidesLabelName, `{}`))
	add(ctfRepo, provider, "3.0.0", contractTestLabel(contract.RequiresLabelName, `{"unknown":true}`))

	t.Run("CTF scan finds older providers and ignores self", func(t *testing.T) {
		out, err := executeCommand(t, "contract", "verify", root, "--against", path, "-o", "yaml")
		require.NoError(t, err)
		require.YAMLEq(t, `
errors: []
missing:
- kind: features
  detail: {capability: example.org/self}
satisfied:
- requirement:
    kind: features
    detail: {capability: example.org/cache}
  source: component:./catalog.ctf//example.org/provider:1.0.0
unverified: []
`, out)
	})

	t.Run("exact providers", func(t *testing.T) {
		ctfPin := "ctf::" + path + "//" + provider + ":2.0.0"
		out, err := executeCommand(t, "contract", "verify", root, "--against", ctfPin)
		require.NoError(t, err)
		require.Contains(t, out, "[MISSING] features capability=example.org/cache")

		for _, pin := range []string{path + "//" + provider + ":3.0.0", repoURL + "//" + provider + ":2.0.0"} {
			out, err := executeCommand(t, "contract", "verify", root, "--against", pin)
			require.ErrorIs(t, err, ErrMissingProvidesLabel)
			require.ErrorContains(t, err, pin)
			require.Empty(t, out)
		}

		ociPin := repoURL + "/component-descriptors/" + provider + ":1.0.0"
		out, err = executeCommand(t, "contract", "resolve", root, "--against", ociPin+","+path, "--against", ctfPin)
		require.NoError(t, err)
		require.Contains(t, out, "[OK] features capability=example.org/cache (component:"+ociPin+")")
	})

	t.Run("unsupported coordinates produce no report", func(t *testing.T) {
		out, err := executeCommand(t, "contract", "verify", root, "--against", repoURL)
		require.ErrorIs(t, err, compver.ErrInvalidReference)
		require.ErrorContains(t, err, "use an exact component reference")
		require.Empty(t, out)

		out, err = executeCommand(t, "contract", "verify", root, "--against", repoURL+"//"+provider)
		require.ErrorIs(t, err, compver.ErrVersionRequired)
		require.Empty(t, out)

		for _, invalid := range []string{"ctf::" + path + "//", "ctf://" + path, "ctf://" + path + "//" + provider + ":1.0.0"} {
			out, err := executeCommand(t, "contract", "verify", root, "--against", invalid)
			require.ErrorIs(t, err, compver.ErrInvalidReference)
			require.Empty(t, out)
		}
	})
}

func contractTestLabel(name, value string) descriptor.Label {
	return descriptor.Label{Name: name, Version: "v1", Signing: true, Value: json.RawMessage(value)}
}
