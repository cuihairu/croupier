package main

import (
	"os"
	"sort"
	"testing"
)

// dgrExtensionsFile is the extension surface file. The base three-way lock
// (TestContractSurfaceMatchesGameOpsDemo / CoversTemplateBindings) parses
// contracts.go only, so the 34-function base surface stays comparable with
// gameops-demo; this test locks the extension file to dgrExtensionIDs.
const dgrExtensionsFile = "contracts_dgr.go"

func TestDGRExtensionSurface(t *testing.T) {
	ext := descriptorIDs(t, dgrExtensionsFile)
	want := append([]string{}, dgrExtensionIDs...)
	sort.Strings(want)
	if len(ext) != len(want) {
		t.Fatalf("demo-game DGR extensions = %v, want exactly %v", ext, want)
	}
	for i := range want {
		if ext[i] != want[i] {
			t.Fatalf("extension surface diverged: have %q where the DGR list has %q", ext[i], want[i])
		}
	}

	// Extensions are sync-only: report.generate stays the single task
	// contract across the whole binary (TestReportGenerateIsTheOnlyTaskContract
	// covers contracts.go; this covers the extension file).
	if n := countTaskDescriptors(t, dgrExtensionsFile); n != 0 {
		t.Fatalf("DGR extensions declare %d task-mode descriptors, want 0", n)
	}

	// Templates never bind extension ids (they are demo acceptance
	// machinery, not gameops template surface).
	raw, err := os.ReadFile(templateBindings)
	if err != nil {
		t.Fatalf("read template bindings: %v", err)
	}
	bound := map[string]bool{}
	for _, m := range templateIDRe.FindAllStringSubmatch(string(raw), -1) {
		bound[m[1]] = true
	}
	for _, id := range dgrExtensionIDs {
		if bound[id] {
			t.Fatalf("template binding %q must not reference a DGR extension", id)
		}
	}
}
