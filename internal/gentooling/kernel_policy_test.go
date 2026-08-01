package gentooling_test

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	shared "github.com/airencracken/gentooling"
	maizegentoo "github.com/airencracken/maize/internal/gentooling"
)

func TestReadPackageKernelPolicyPreservesStaticDynamicAndUseEvidence(t *testing.T) {
	t.Parallel()

	repository := t.TempDir()
	ebuild := filepath.Join(repository, "app-misc", "example", "example-1.ebuild")
	writeFile(t, filepath.Dir(ebuild), filepath.Base(ebuild), `
CONFIG_CHECK="MODULES ~MODVERSIONS"
pkg_setup() {
	if use seccomp ; then
		CONFIG_CHECK+=" SECCOMP_FILTER"
	fi
	check_extra_config
}
`)
	candidate := shared.RepositoryCandidate{
		ID: shared.PackageID{
			Category: "app-misc", Name: "example", Version: "1", Repository: "test",
		},
		Inherited: []string{"linux-info"},
	}
	policy, err := maizegentoo.ReadPackageKernelPolicy(
		context.Background(), candidate,
		[]shared.Repository{{Name: "test", Location: repository}},
		[]string{"seccomp"}, false,
	)
	if err != nil {
		t.Fatal(err)
	}
	if policy.Package.CPV() != "app-misc/example-1" ||
		len(policy.Requirements) != 3 || policy.Invocations != 1 ||
		len(policy.Dynamic) != 0 {
		t.Fatalf("policy = %#v", policy)
	}
	var conditional maizegentoo.PackageKernelRequirement
	for _, requirement := range policy.Requirements {
		if requirement.Symbol == "SECCOMP_FILTER" {
			conditional = requirement
		}
	}
	if !conditional.Active || len(conditional.Conditions) != 1 ||
		conditional.Provenance.Source != ebuild {
		t.Fatalf("conditional requirement = %#v", conditional)
	}
}

func TestReadPackageKernelPolicyStrictlyRejectsDynamicEvidenceAtomically(t *testing.T) {
	t.Parallel()

	repository := t.TempDir()
	ebuild := filepath.Join(repository, "app-misc", "example", "example-1.ebuild")
	writeFile(t, filepath.Dir(ebuild), filepath.Base(ebuild), `
CONFIG_CHECK="${RUNTIME_SYMBOL}"
pkg_setup() {
	check_extra_config
}
`)
	candidate := shared.RepositoryCandidate{ID: shared.PackageID{
		Category: "app-misc", Name: "example", Version: "1", Repository: "test",
	}}
	policy, err := maizegentoo.ReadPackageKernelPolicy(
		context.Background(), candidate,
		[]shared.Repository{{Name: "test", Location: repository}}, nil, true,
	)
	if err == nil || !reflect.DeepEqual(policy, maizegentoo.PackageKernelPolicy{}) {
		t.Fatalf("strict dynamic policy returned %#v, %v", policy, err)
	}
}

func TestReadPackageKernelPolicyAcceptsBoundedConfigCheckSelfAppend(t *testing.T) {
	t.Parallel()

	repository := t.TempDir()
	ebuild := filepath.Join(repository, "net-wireless", "bluez", "bluez-5.ebuild")
	writeFile(t, filepath.Dir(ebuild), filepath.Base(ebuild), `
pkg_setup() {
	if use mesh ; then
		CONFIG_CHECK="${CONFIG_CHECK} ~BT_MESH"
	fi
	check_extra_config
}
`)
	policy, err := maizegentoo.ReadPackageKernelPolicy(
		context.Background(),
		shared.RepositoryCandidate{
			ID:        shared.PackageID{Category: "net-wireless", Name: "bluez", Version: "5", Repository: "test"},
			Inherited: []string{"linux-info"},
		},
		[]shared.Repository{{Name: "test", Location: repository}},
		[]string{"mesh"}, false,
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(policy.Dynamic) != 0 || len(policy.Requirements) != 1 ||
		policy.Requirements[0].Symbol != "BT_MESH" ||
		!policy.Requirements[0].Active ||
		policy.Requirements[0].Expectation != maizegentoo.KernelEnabled ||
		policy.Requirements[0].Severity != maizegentoo.KernelWarning {
		t.Fatalf("bounded append policy = %#v", policy)
	}
}

func TestEvaluatePackageKernelPolicyResolvesMergeTypeGuards(t *testing.T) {
	t.Parallel()

	repository := t.TempDir()
	ebuild := filepath.Join(repository, "sys-apps", "bubblewrap", "bubblewrap-1.ebuild")
	writeFile(t, filepath.Dir(ebuild), filepath.Base(ebuild), `
pkg_setup() {
	if [[ "${MERGE_TYPE}" == "source" ]] ; then
		CONFIG_CHECK="NAMESPACES"
	fi
	if [[ "${MERGE_TYPE}" != "source" ]] ; then
		CONFIG_CHECK+=" BINFMT_MISC"
	fi
	check_extra_config
}
`)
	candidate := shared.RepositoryCandidate{
		ID:        shared.PackageID{Category: "sys-apps", Name: "bubblewrap", Version: "1", Repository: "test"},
		Inherited: []string{"linux-info"},
	}
	for _, test := range []struct {
		name      string
		mergeType shared.MergeType
		active    string
	}{
		{name: "source", mergeType: shared.MergeSource, active: "NAMESPACES"},
		{name: "binary", mergeType: shared.MergeBinary, active: "BINFMT_MISC"},
		{name: "build-only", mergeType: shared.MergeBuildOnly, active: "BINFMT_MISC"},
	} {
		test := test
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			policy, err := maizegentoo.EvaluatePackageKernelPolicy(
				context.Background(), candidate,
				[]shared.Repository{{Name: "test", Location: repository}},
				shared.KernelRequirementContext{Phase: "pkg_setup", MergeType: test.mergeType},
			)
			if err != nil {
				t.Fatal(err)
			}
			if len(policy.Dynamic) != 0 || len(policy.Requirements) != 2 {
				t.Fatalf("merge policy = %#v", policy)
			}
			for _, requirement := range policy.Requirements {
				if requirement.Active != (requirement.Symbol == test.active) {
					t.Fatalf("%s requirement = %#v", test.mergeType, requirement)
				}
			}
		})
	}
}

func TestReadPackageKernelPolicyAcceptsPythonAssociativeArrayContract(t *testing.T) {
	t.Parallel()

	repository := t.TempDir()
	eclass := filepath.Join(repository, "eclass", "python-r1.eclass")
	writeFile(t, filepath.Dir(eclass), filepath.Base(eclass), `
declare -rgA _PYTHON_KERNEL_CONFIGS=( ["CROSS_MEMORY_ATTACH"]="test_external_inspection" )
python_check_kernel() {
	local CONFIG_CHECK
	for config in "${!_PYTHON_KERNEL_CONFIGS[@]}" ; do
		CONFIG_CHECK+="~${config} "
	done
	check_extra_config
}
`)
	ebuild := filepath.Join(repository, "dev-lang", "python", "python-3.ebuild")
	writeFile(t, filepath.Dir(ebuild), filepath.Base(ebuild), `
pkg_setup() {
	python_check_kernel
}
`)
	policy, err := maizegentoo.ReadPackageKernelPolicy(
		context.Background(),
		shared.RepositoryCandidate{
			ID:        shared.PackageID{Category: "dev-lang", Name: "python", Version: "3", Repository: "test"},
			Inherited: []string{"python-r1", "linux-info"},
		},
		[]shared.Repository{{Name: "test", Location: repository}}, nil, false,
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(policy.Dynamic) != 0 || len(policy.Requirements) != 1 ||
		policy.Requirements[0].Symbol != "CROSS_MEMORY_ATTACH" {
		t.Fatalf("Python policy = %#v", policy)
	}
}

func TestReadPackageKernelPolicyRejectsUnboundedSelfReferenceAtomically(t *testing.T) {
	t.Parallel()

	repository := t.TempDir()
	ebuild := filepath.Join(repository, "app-misc", "hostile", "hostile-1.ebuild")
	writeFile(t, filepath.Dir(ebuild), filepath.Base(ebuild), `
pkg_setup() {
	CONFIG_CHECK="${CONFIG_CHECK} MODULES ${CONFIG_CHECK}"
	check_extra_config
}
`)
	policy, err := maizegentoo.ReadPackageKernelPolicy(
		context.Background(),
		shared.RepositoryCandidate{ID: shared.PackageID{
			Category: "app-misc", Name: "hostile", Version: "1", Repository: "test",
		}},
		[]shared.Repository{{Name: "test", Location: repository}}, nil, true,
	)
	if err == nil || !reflect.DeepEqual(policy, maizegentoo.PackageKernelPolicy{}) {
		t.Fatalf("unbounded self-reference returned %#v, %v", policy, err)
	}
}

func TestReadInstalledModulePackagesFindsTargetRebuilds(t *testing.T) {
	t.Parallel()

	vdb := t.TempDir()
	writeInstalled(t, vdb, "sys-fs/zfs-kmod-2.3", map[string]string{
		"INHERITED": "linux-info linux-mod-r1",
		"CONTENTS":  "obj /lib/modules/6.12/extra/zfs.ko.zst hash 1\n",
	})
	packages, err := maizegentoo.ReadInstalledModulePackages(
		context.Background(), shared.SystemPaths{VDB: vdb}, "6.13",
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(packages) != 1 || !packages[0].NeedsRebuild ||
		packages[0].RebuildState != "target_missing" ||
		len(packages[0].Modules) != 1 {
		t.Fatalf("module packages = %#v", packages)
	}
}

func TestReadInstalledModulePackagesRejectsHostileTargetAtomically(t *testing.T) {
	t.Parallel()

	packages, err := maizegentoo.ReadInstalledModulePackages(
		context.Background(), shared.SystemPaths{VDB: t.TempDir()}, "../escape",
	)
	if err == nil || packages != nil {
		t.Fatalf("hostile target returned %#v, %v", packages, err)
	}
}

func TestReadInstalledModulePackagesDoesNotNeedLiveModulesTree(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	vdb := filepath.Join(root, "vdb")
	writeInstalled(t, vdb, "sys-kernel/module-1", map[string]string{
		"INHERITED": "linux-mod-r1",
		"CONTENTS":  "",
	})
	if err := os.RemoveAll(filepath.Join(root, "lib", "modules")); err != nil {
		t.Fatal(err)
	}
	packages, err := maizegentoo.ReadInstalledModulePackages(
		context.Background(), shared.SystemPaths{VDB: vdb}, "",
	)
	if err != nil || len(packages) != 1 ||
		packages[0].RebuildState != "no_module_artifacts" {
		t.Fatalf("module packages = %#v, %v", packages, err)
	}
}
