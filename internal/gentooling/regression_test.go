package gentooling_test

import (
	"context"
	maizegentoo "github.com/airencracken/maize/internal/gentooling"
	"testing"
)

func TestAuditMissingCandidateCannotEraseKernelPolicy(t *testing.T) {
	paths := systemSnapshotFixture(t)
	writeInstalled(t, paths.VDB, "app-misc/example-1", map[string]string{"INHERITED": "linux-info", "IUSE": "feature", "USE": "feature"})
	snapshot, err := maizegentoo.ReadSystemSnapshotForKernel(context.Background(), paths, nil, 2, maizegentoo.SnapshotStabilized, "7.1.5")
	if err == nil && len(snapshot.DynamicKernelPolicy) == 0 {
		t.Fatalf("missing candidate silently erased installed linux-info policy: installed=%d static=%d unresolved=%d issues=%d", len(snapshot.Installed.Packages), len(snapshot.KernelPolicy), len(snapshot.DynamicKernelPolicy), snapshot.CandidateIssues)
	}
}
