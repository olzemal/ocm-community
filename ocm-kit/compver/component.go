// Package compver provides shared access to OCM component versions.
package compver

import (
	"context"
	"fmt"
	"strings"

	descriptor "ocm.software/open-component-model/bindings/go/descriptor/runtime"
	"ocm.software/open-component-model/bindings/go/oci/compref"
	ctfv1 "ocm.software/open-component-model/bindings/go/oci/spec/repository/v1/ctf"
	ociv1 "ocm.software/open-component-model/bindings/go/oci/spec/repository/v1/oci"
)

// Component is a loaded component version. Close it when finished to remove
// temporary repository files.
type Component struct {
	Repository *OCIRepository
	Descriptor *descriptor.Descriptor
	BaseURL    string
	Ref        string
}

// Close removes the temporary files owned by the component's repository.
func (c *Component) Close() error { return c.Repository.Close() }

const ctfPrefix = "ctf::"

var errEmptyCTFPath = fmt.Errorf("%w: empty CTF path", ErrInvalidReference)

// Open resolves an OCI or CTF reference and loads its component descriptor.
// A bare CTF path selects its only component version. Registry credentials are
// discovered from the OCM and Docker configuration.
func Open(ctx context.Context, arg string) (*Component, error) {
	ref, err := compref.Parse(arg)
	if err != nil {
		if strings.Contains(arg, "//") {
			return nil, fmt.Errorf("%w: %w", ErrInvalidReference, err)
		}
		// Bare CTF paths select their single component version below.
		ref = &compref.Ref{Repository: &ctfv1.Repository{FilePath: strings.TrimPrefix(arg, ctfPrefix)}}
	}
	return openComponent(ctx, arg, ref)
}

// OpenCoordinate opens an exact component version or a local CTF repository.
// On success exactly one is non-nil; the caller must close it.
func OpenCoordinate(ctx context.Context, arg string) (*Component, *CTFRepository, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	selector := arg
	if _, rest, ok := strings.Cut(selector, "::"); ok {
		selector = rest
	}
	// Ignore a transport's scheme delimiter when looking for a selector.
	if scheme, rest, ok := strings.Cut(selector, "://"); ok && !strings.Contains(scheme, "/") {
		selector = rest
	}
	if strings.Contains(selector, "//") || strings.Contains(selector, "/"+compref.DefaultPrefix+"/") {
		ref, err := compref.Parse(arg)
		if err != nil {
			return nil, nil, fmt.Errorf("%w: %w", ErrInvalidReference, err)
		}
		if spec, ok := ref.Repository.(*ctfv1.Repository); ok && spec.FilePath == "" {
			return nil, nil, errEmptyCTFPath
		}
		component, err := openComponent(ctx, arg, ref)
		return component, nil, err
	}

	typed, err := compref.ParseRepository(arg)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %w", ErrInvalidReference, err)
	}
	spec, ok := typed.(*ctfv1.Repository)
	if !ok {
		return nil, nil, fmt.Errorf("%w: use an exact component reference (<repo>//<name>:<version>) for OCI providers", ErrInvalidReference)
	}
	if spec.FilePath == "" {
		return nil, nil, errEmptyCTFPath
	}
	repo, err := OpenCTF(ctx, spec.FilePath)
	return nil, repo, err
}

func openComponent(ctx context.Context, arg string, ref *compref.Ref) (*Component, error) {
	if ref.Digest != "" {
		return nil, ErrDigestPinnedReference
	}
	if ref.Component != "" && ref.Version == "" {
		return nil, ErrVersionRequired
	}
	component := &Component{Ref: arg, BaseURL: CTFPlaceholderHost}
	keepOpen := false
	defer func() {
		if !keepOpen && component.Repository != nil {
			_ = component.Repository.Close()
		}
	}()
	switch spec := ref.Repository.(type) {
	case *ociv1.Repository:
		repoURL := ociRepositoryURL(spec)
		repo, err := openConfiguredRepository(ctx, repoURL)
		if err != nil {
			return nil, err
		}
		component.Repository = repo
		component.BaseURL = repoURL
		if _, hostPath, found := strings.Cut(repoURL, "://"); found {
			component.BaseURL = hostPath
		}
	case *ctfv1.Repository:
		repo, err := OpenCTF(ctx, spec.FilePath)
		if err != nil {
			return nil, err
		}
		component.Repository = repo.OCIRepository
		if ref.Component == "" {
			cvs, err := repo.ComponentVersions(ctx)
			if err != nil {
				return nil, err
			}
			switch len(cvs) {
			case 0:
				return nil, fmt.Errorf("no component versions in CTF %q", spec.FilePath)
			case 1:
				ref.Component, ref.Version = cvs[0].Name, cvs[0].Version
			default:
				lines := make([]string, len(cvs))
				for i, c := range cvs {
					lines[i] = c.Name + ":" + c.Version
				}
				return nil, fmt.Errorf("CTF %q holds several component versions, pass %s%s//<name>:<version> with one of:\n%s",
					spec.FilePath, ctfPrefix, spec.FilePath, strings.Join(lines, "\n"))
			}
		}
		component.Ref = ctfPrefix + spec.FilePath + "//" + ref.Component + ":" + ref.Version
	default:
		return nil, fmt.Errorf("unsupported repository type %T", ref.Repository)
	}
	desc, err := component.Repository.GetComponentVersion(ctx, ref.Component, ref.Version)
	if err != nil {
		return nil, fmt.Errorf("get component version %s:%s: %w", ref.Component, ref.Version, err)
	}
	component.Descriptor = desc
	keepOpen = true
	return component, nil
}

func ociRepositoryURL(spec *ociv1.Repository) string {
	if spec.SubPath == "" {
		return spec.BaseUrl
	}
	return spec.BaseUrl + "/" + spec.SubPath
}

func openConfiguredRepository(ctx context.Context, repoURL string) (*OCIRepository, error) {
	if scheme, _, ok := strings.Cut(repoURL, "://"); ok && scheme != "http" && scheme != "https" && scheme != "oci" {
		return nil, fmt.Errorf("%w: unsupported OCI transport %q", ErrInvalidReference, scheme)
	}
	client, err := NewAuthClient(ctx, "")
	if err != nil {
		return nil, fmt.Errorf("create auth client: %w", err)
	}
	return OpenRepository(repoURL, WithAuthClient(client))
}
