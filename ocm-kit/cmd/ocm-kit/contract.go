package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"syscall"

	"github.com/spf13/cobra"
	descriptor "ocm.software/open-component-model/bindings/go/descriptor/runtime"
	"sigs.k8s.io/yaml"

	"github.com/open-component-model/community/ocm-kit/compver"
	"github.com/open-component-model/community/ocm-kit/contract"
)

var ErrorMissingFlag = errors.New("missing flag")
var ErrMissingProvidesLabel = errors.New("missing " + contract.ProvidesLabelName + " label")

type contractOptions struct {
	output  string
	against []string
}

func (o *contractOptions) show(cmd *cobra.Command, ref string) error {
	opened, err := compver.Open(cmd.Context(), ref)
	if err != nil {
		return err
	}
	defer func() { _ = opened.Close() }()
	c, err := contract.GetContract(opened.Descriptor)
	if err != nil {
		return err
	}
	return writeYAML(cmd.OutOrStdout(), c)
}

func (o *contractOptions) verify(cmd *cobra.Command, ref string) error {
	if len(o.against) == 0 {
		return fmt.Errorf("%w: supply --against with exact provider component references or local CTF paths", ErrorMissingFlag)
	}
	ctx := cmd.Context()
	opened, err := compver.Open(ctx, ref)
	if err != nil {
		return err
	}
	defer func() { _ = opened.Close() }()
	c, err := contract.GetContract(opened.Descriptor)
	if err != nil {
		return err
	}
	consumer := &opened.Descriptor.Component
	var providers []contract.Provider
	for _, coordinate := range o.against {
		providers, err = appendProviders(ctx, providers, coordinate, consumer)
		if err != nil {
			return fmt.Errorf("provider %q: %w", coordinate, err)
		}
	}
	probe, err := contract.NewCatalogProbe(providers)
	if err != nil {
		return err
	}
	result, err := contract.Verify(ctx, c, probe)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if o.output == "yaml" {
		return writeYAML(cmd.OutOrStdout(), result)
	}
	return writeResult(cmd.OutOrStdout(), opened.Ref, result)
}

func appendProviders(ctx context.Context, providers []contract.Provider, coordinate string, consumer *descriptor.Component) ([]contract.Provider, error) {
	component, repo, err := compver.OpenCoordinate(ctx, coordinate)
	if err != nil {
		return nil, err
	}
	if component != nil {
		defer func() { _ = component.Close() }()
		return appendProvider(providers, coordinate, component.Descriptor)
	}
	defer func() { _ = repo.Close() }()
	versions, err := repo.ComponentVersions(ctx)
	if err != nil {
		return nil, fmt.Errorf("list component versions for %q: %w", coordinate, err)
	}
	for _, version := range versions {
		source := coordinate + "//" + version.Name + ":" + version.Version
		desc, err := repo.GetComponentVersion(ctx, version.Name, version.Version)
		if err != nil {
			return nil, fmt.Errorf("load %q: %w", source, err)
		}
		if desc.Component.Name == consumer.Name && desc.Component.Version == consumer.Version {
			continue
		}
		providers, err = appendProvider(providers, source, desc)
		if err != nil && !errors.Is(err, ErrMissingProvidesLabel) {
			return nil, err
		}
	}
	return providers, ctx.Err()
}

func appendProvider(providers []contract.Provider, source string, desc *descriptor.Descriptor) ([]contract.Provider, error) {
	if !slices.ContainsFunc(desc.Component.Labels, func(label descriptor.Label) bool {
		return label.Name == contract.ProvidesLabelName
	}) {
		return providers, ErrMissingProvidesLabel
	}
	provider, err := contract.GetContract(desc)
	if err != nil {
		return nil, fmt.Errorf("decode contract for %q: %w", source, err)
	}
	return append(providers, contract.Provider{Ref: source, Contract: provider}), nil
}

func newContractCommand() *cobra.Command {
	group := &cobra.Command{
		Use:           "contract",
		Short:         "Inspect and evaluate component contracts",
		SilenceErrors: true,
		SilenceUsage:  true,
	}

	group.AddCommand(newShowCommand(), newVerifyCommand())

	return group
}

func newShowCommand() *cobra.Command {
	opts := &contractOptions{}
	cmd := &cobra.Command{
		Use:           "show <component-ref>",
		Short:         "Print a component contract",
		SilenceErrors: true,
		SilenceUsage:  true,
		Args:          cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			cmd.SetContext(ctx)
			return opts.show(cmd, args[0])
		},
	}
	return cmd
}

func newVerifyCommand() *cobra.Command {
	opts := &contractOptions{}
	cmd := &cobra.Command{
		Use:           "verify <component-ref>",
		Short:         "Verify requirements against provider contracts",
		Aliases:       []string{"resolve"},
		SilenceErrors: true,
		SilenceUsage:  true,
		Args:          cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			cmd.SetContext(ctx)
			return opts.verify(cmd, args[0])
		},
	}
	cmd.Flags().StringVarP(&opts.output, "output", "o", "text", "Output format (text or yaml)")
	cmd.Flags().StringSliceVar(&opts.against, "against", nil, "Exact OCM provider component references or local CTF paths (repeat or comma-separate)")
	return cmd
}

func writeYAML(out io.Writer, value any) error {
	data, err := yaml.Marshal(value)
	if err != nil {
		return err
	}
	_, err = out.Write(data)
	return err
}

func writeResult(out io.Writer, ref string, result *contract.Result) error {
	_, err := fmt.Fprintf(out, "Requirements for %s\n\n", ref)
	if err != nil {
		return err
	}
	_, err = io.WriteString(out, result.String())
	return err
}
