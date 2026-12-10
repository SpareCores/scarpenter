/*
This Source Code Form is subject to the terms of the Mozilla Public
License, v. 2.0. If a copy of the MPL was not distributed with this
file, You can obtain one at https://mozilla.org/MPL/2.0/.
*/

package ovh

import (
	"slices"
	"testing"

	"github.com/SpareCores/scarpenter/pkg/vendors/vendortest"
)

type snapServer struct {
	VendorID     string  `json:"vendor_id"`
	APIReference string  `json:"api_reference"`
	Status       string  `json:"status"`
	Arch         string  `json:"cpu_architecture"`
	Accelerators float64 `json:"accelerator_count"`
	VCPUs        int64   `json:"vcpus"`
	MemoryMiB    int64   `json:"memory_amount"`
	StorageSize  float64 `json:"storage_size"`
	Storages     []struct {
		Size float64 `json:"size"`
	} `json:"storages"`
}

func ovhServers(t testing.TB) []snapServer {
	out := vendortest.SnapshotRows[snapServer](t, "server", "ovh")
	if len(out) == 0 {
		t.Fatal("the snapshot has no OVH servers")
	}
	return out
}

// retiredAtKeeper are the classified families the snapshot has no active type of:
// Keeper keeps their types as inactive rows.
var retiredAtKeeper = slices.Concat(legacyFamilies, []string{"b300", "g1", "g2", "g3"})

// Every Keeper OVH family of the committed snapshot is launched or excluded, a
// launched one is an active x86_64 type, one with accelerators is of a GPU family,
// and everything the snapshot marks inactive is excluded (plan 18: a test asserts
// every family is launched, excluded or mapped).
func TestEveryFamilyIsClassified(t *testing.T) {
	seen := map[string]bool{}
	for _, s := range ovhServers(t) {
		fam := Family(s.APIReference)
		seen[fam] = seen[fam] || s.Status == "active"
		if s.Status != "active" && slices.Contains(retiredAtKeeper, fam) {
			continue // the catalog skips its inactive rows
		}
		ok, reason := Launchable(s.APIReference)
		if !ok && reason == "" {
			t.Errorf("%s: family %q is neither launched nor excluded", s.APIReference, fam)
		}
		if ok && s.Arch != "x86_64" {
			t.Errorf("%s is launched but is %s", s.APIReference, s.Arch)
		}
		if ok && (s.Accelerators > 0) != slices.Contains(gpuFamilies, fam) {
			t.Errorf("%s has %v accelerators and is of a GPU family: %v", s.APIReference, s.Accelerators, slices.Contains(gpuFamilies, fam))
		}
		if ok && s.Status != "active" {
			t.Errorf("%s is launched but Keeper marks it %s", s.APIReference, s.Status)
		}
		if s.Status == "inactive" && ok {
			t.Errorf("inactive %s is launched", s.APIReference)
		}
	}
	for _, f := range slices.Concat(LaunchedFamilies(), ExcludedFamilies()) {
		// A family with no active type in the snapshot is one Keeper retired: it
		// stays classified, so that a running node of one still resolves.
		if retired := slices.Contains(retiredAtKeeper, f); retired == seen[f] {
			t.Errorf("family %s is classified, in the snapshot: %v, listed as retired at Keeper: %v (stale or unlisted)",
				f, seen[f], retired)
		}
	}
	if !slices.IsSorted(ExcludedFamilies()) {
		t.Error("ExcludedFamilies is sorted")
	}
}

func TestFamilyAndFlex(t *testing.T) {
	for in, want := range map[string]string{"b3-8": "b3", "c3-16-flex": "c3", "t1-le-45": "t1", "d2-2": "d2", "vps": "vps"} {
		if got := Family(in); got != want {
			t.Errorf("Family(%s) = %s", in, got)
		}
	}
	// -flex variants are separate launched types.
	if ok, _ := Launchable("b3-8-flex"); !ok {
		t.Error("b3-8-flex is launched")
	}
	if ok, _ := Launchable("l4-90"); !ok {
		t.Error("the GPU families are launched")
	}
	if ok, why := Launchable("g2-15"); ok || why != ReasonGPU {
		t.Error("the retired GPU families are excluded")
	}
	if ok, why := Launchable("bm-s1"); ok || why != ReasonMetal {
		t.Error("metal is excluded")
	}
	if ok, why := Launchable("zz9-1"); ok || why != "" {
		t.Error("an unknown family is neither")
	}
}

// flavorDiskGB is the root disk of a snapshot type as Nova lists its flavor: the
// storage_size, or the smallest of several disks.
func flavorDiskGB(s snapServer) int64 {
	if len(s.Storages) > 1 {
		m := s.Storages[0].Size
		for _, st := range s.Storages {
			m = min(m, st.Size)
		}
		return int64(m)
	}
	return int64(s.StorageSize)
}

// The types with several disks (i1, t1, t2, h100, h200) have a storage_size that
// holds the local NVMe disks too: their root is the smallest disk, and the
// multiDiskRootGB table of RootDiskForType agrees with the snapshot.
func TestMultiDiskRootsMatchKeeper(t *testing.T) {
	for _, s := range ovhServers(t) {
		// An inactive row (b300) is skipped by the catalog; once active it needs its table entry.
		if ok, _ := Launchable(s.APIReference); !ok || s.Status != "active" || len(s.Storages) < 2 {
			continue
		}
		if got, want := flavorDiskGB(s), int64(multiDiskRootGB[Family(s.APIReference)]); got != want {
			t.Errorf("%s: smallest disk %d GB, table %d GB", s.APIReference, got, want)
		}
	}
}
