package gentooling

import (
	"context"
	"fmt"
	"slices"

	shared "github.com/airencracken/gentooling"
	"github.com/airencracken/maize/internal/domain"
)

type SelectionKind string

const (
	SelectionPackage SelectionKind = "package"
	SelectionSet     SelectionKind = "set"
)

type SelectionEvidence struct {
	Value      string
	Kind       SelectionKind
	Provenance domain.Provenance
}

type SelectionsEvidence struct {
	World  []SelectionEvidence
	System []SelectionEvidence
}

type SnapshotConsistency string

const (
	SnapshotLocked     SnapshotConsistency = "locked-and-stabilized"
	SnapshotStabilized SnapshotConsistency = "stabilized-lockless"
)

type RepositoryEvidence struct {
	Name       string
	Location   string
	Priority   int
	Main       bool
	Masters    []string
	Provenance domain.Provenance
}

type SystemSnapshotEvidence struct {
	Installed           shared.InstalledInventory
	Config              EffectiveConfigEvidence
	Repositories        []RepositoryEvidence
	Selections          SelectionsEvidence
	Consistency         SnapshotConsistency
	KernelPolicy        []PackageKernelRequirement
	DynamicKernelPolicy []DynamicKernelPolicy
	CandidateIssues     int
}

// ReadSystemSnapshot obtains one mutually consistent view of installed
// packages, effective Portage policy, and world/system selections. It uses
// strict installed-package evidence and excludes CONTENTS payloads.
func ReadSystemSnapshot(
	ctx context.Context,
	paths shared.SystemPaths,
	environment []string,
	attempts int,
) (SystemSnapshotEvidence, error) {
	return ReadSystemSnapshotWithConsistency(
		ctx, paths, environment, attempts, SnapshotLocked,
	)
}

func ReadSystemSnapshotWithConsistency(
	ctx context.Context,
	paths shared.SystemPaths,
	environment []string,
	attempts int,
	consistency SnapshotConsistency,
) (SystemSnapshotEvidence, error) {
	return ReadSystemSnapshotForKernel(ctx, paths, environment, attempts, consistency, "")
}

func ReadSystemSnapshotForKernel(
	ctx context.Context,
	paths shared.SystemPaths,
	environment []string,
	attempts int,
	consistency SnapshotConsistency,
	kernelRelease string,
) (SystemSnapshotEvidence, error) {
	sharedConsistency, err := sharedSnapshotConsistency(consistency)
	if err != nil {
		return SystemSnapshotEvidence{}, err
	}
	snapshot, err := shared.ReadSystemSnapshot(ctx, paths, shared.SnapshotOptions{
		Installed: shared.InstalledOptions{
			Integrity:       shared.RequireComplete,
			IncludeContents: false,
		},
		Config: shared.ConfigOptions{
			Environment: append([]string(nil), environment...),
		},
		Candidates:        shared.CandidateOptions{Integrity: shared.AllowPartial},
		IncludeCandidates: true,
		Attempts:          attempts, Consistency: sharedConsistency,
	})
	if err != nil {
		return SystemSnapshotEvidence{}, err
	}
	result := SystemSnapshotEvidence{
		Installed: snapshot.Installed, Config: configEvidence(snapshot.Config),
		Repositories:    repositoriesEvidence(snapshot.Repositories),
		Selections:      selectionsEvidence(snapshot.Selections),
		Consistency:     consistencyEvidence(snapshot.Consistency),
		CandidateIssues: len(snapshot.Candidates.Issues),
	}
	for _, installed := range snapshot.Installed.Packages {
		candidate, found := matchingCandidate(snapshot.Candidates.Candidates, installed)
		if slices.Contains(installed.Inherited, "linux-info") &&
			(!found || !slices.Contains(candidate.Inherited, "linux-info")) {
			result.DynamicKernelPolicy = append(result.DynamicKernelPolicy, DynamicKernelPolicy{
				Package: installed.ID, Origin: "installed package", Function: "pkg_setup",
				Reason:     "installed linux-info kernel requirements are unavailable in the matching repository version",
				Provenance: domain.Provenance{Kind: domain.SourcePackage, Source: installed.ID.CPV(), Detail: "installed INHERITED includes linux-info"},
			})
			continue
		}
		if !found || !slices.Contains(candidate.Inherited, "linux-info") {
			continue
		}
		policy, policyErr := EvaluatePackageKernelPolicy(ctx, candidate, snapshot.Repositories, shared.KernelRequirementContext{
			Phase: "pkg_setup", KernelRelease: kernelRelease, MergeType: shared.MergeSource,
			InstalledUSE: append([]string(nil), installed.EnabledUse...),
		})
		if policyErr != nil {
			return SystemSnapshotEvidence{}, policyErr
		}
		result.KernelPolicy = append(result.KernelPolicy, policy.Requirements...)
		result.DynamicKernelPolicy = append(result.DynamicKernelPolicy, policy.Dynamic...)
	}
	return result, nil
}

func matchingCandidate(
	candidates []shared.RepositoryCandidate,
	installed shared.InstalledPackage,
) (shared.RepositoryCandidate, bool) {
	for _, candidate := range candidates {
		if candidate.ID.Category == installed.ID.Category &&
			candidate.ID.Name == installed.ID.Name &&
			candidate.ID.Version == installed.ID.Version &&
			candidate.ID.Repository == installed.ID.Repository {
			return candidate, true
		}
	}
	return shared.RepositoryCandidate{}, false
}

func sharedSnapshotConsistency(value SnapshotConsistency) (shared.SnapshotConsistency, error) {
	switch value {
	case SnapshotLocked:
		return shared.LockedAndStabilized, nil
	case SnapshotStabilized:
		return shared.StabilizedLockless, nil
	default:
		return 0, fmt.Errorf("invalid snapshot consistency %q", value)
	}
}

func consistencyEvidence(value shared.SnapshotConsistency) SnapshotConsistency {
	if value == shared.StabilizedLockless {
		return SnapshotStabilized
	}
	return SnapshotLocked
}

func repositoriesEvidence(repositories []shared.Repository) []RepositoryEvidence {
	result := make([]RepositoryEvidence, 0, len(repositories))
	for _, repository := range repositories {
		detail := "repository configuration"
		source := repository.Source.Path
		kind := domain.SourceConfig
		if source == "" {
			source = "caller"
			kind = domain.SourceOperator
			detail = "explicit repository path"
		}
		if repository.Source.Line > 0 {
			detail = fmt.Sprintf("%s at line %d", detail, repository.Source.Line)
		}
		result = append(result, RepositoryEvidence{
			Name: repository.Name, Location: repository.Location,
			Priority: repository.Priority, Main: repository.Main,
			Masters: append([]string(nil), repository.Masters...),
			Provenance: domain.Provenance{
				Kind: kind, Source: source, Detail: detail,
			},
		})
	}
	return result
}

func selectionsEvidence(selections shared.Selections) SelectionsEvidence {
	return SelectionsEvidence{
		World:  translateSelections(selections.World, false),
		System: translateSelections(selections.System, true),
	}
}

func translateSelections(selections []shared.Selection, profile bool) []SelectionEvidence {
	result := make([]SelectionEvidence, 0, len(selections))
	for _, selection := range selections {
		kind := SelectionPackage
		if selection.Kind == shared.SetSelection {
			kind = SelectionSet
		}
		sourceKind := domain.SourceConfig
		detail := "world selection"
		if profile {
			sourceKind = domain.SourceProfile
			detail = "effective system selection"
		}
		if selection.Source.Line > 0 {
			detail = fmt.Sprintf("%s at line %d", detail, selection.Source.Line)
		}
		result = append(result, SelectionEvidence{
			Value: selection.Value,
			Kind:  kind,
			Provenance: domain.Provenance{
				Kind: sourceKind, Source: selection.Source.Path, Detail: detail,
			},
		})
	}
	return result
}
