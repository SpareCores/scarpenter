/*
This Source Code Form is subject to the terms of the Mozilla Public
License, v. 2.0. If a copy of the MPL was not distributed with this
file, You can obtain one at https://mozilla.org/MPL/2.0/.
*/

package catalog_test

import (
	"encoding/json"
	"runtime"
	"slices"
	"testing"

	corev1 "k8s.io/api/core/v1"

	keeper "github.com/SpareCores/sc-keeper-go"

	"github.com/SpareCores/scarpenter/pkg/apis/v1alpha1"
	"github.com/SpareCores/scarpenter/pkg/catalog"
	"github.com/SpareCores/scarpenter/pkg/catalog/catalogtest"
	"github.com/SpareCores/scarpenter/pkg/catalog/model"
)

func TestKeeperSourceFilters(t *testing.T) {
	c, _ := refreshed(t, catalog.Scope{"hcloud": {"fsn1"}})
	its := all(t, c, catalog.Filter{})
	if len(its) != 13 {
		t.Fatalf("hcloud has %d types in fsn1, want 13 (the active ones with a price)", len(its))
	}
	for _, it := range its {
		if len(it.Offerings) != 1 {
			t.Errorf("%s has %d offerings: hcloud has no zones and no spot", it.Name, len(it.Offerings))
			continue
		}
		o := it.Offerings[0]
		if !o.Requirements.Get(corev1.LabelTopologyZone).Has("fsn1") || !o.Requirements.Get(corev1.LabelTopologyRegion).Has("fsn1") ||
			!o.Requirements.Get("karpenter.sh/capacity-type").Has("on-demand") {
			t.Errorf("%s: %v", it.Name, reqLines(o.Requirements))
		}
		if !o.Requirements.Get(v1alpha1.LabelCountry).Has("de") {
			t.Errorf("%s: country %v", it.Name, reqLines(o.Requirements))
		}
	}
}

func TestGCPUsesKeepersNumericIDsAndTheVendorsNames(t *testing.T) {
	c, _ := refreshed(t, catalog.Scope{"gcp": {"europe-west3"}}, "gcp")
	its := all(t, c, catalog.Filter{})
	if len(its) < 100 {
		t.Fatalf("gcp has %d types", len(its))
	}
	it := byName(its, "gcp.n2-standard-4")
	if it == nil {
		t.Fatal("no n2-standard-4")
	}
	// The region label is the vendor's name (Keeper's id is 1300); zones are
	// the vendor's names with Keeper's numeric IDs.
	if r := it.Requirements.Get(corev1.LabelTopologyRegion); r.Len() != 1 || !r.Has("europe-west3") {
		t.Errorf("regions = %v", r.Values())
	}
	zones, ids := it.Requirements.Get(corev1.LabelTopologyZone), it.Requirements.Get(v1alpha1.LabelZoneID)
	if !zones.Has("europe-west3-a") || !zones.Has("europe-west3-b") || !zones.Has("europe-west3-c") {
		t.Errorf("zones = %v", zones.Values())
	}
	for _, id := range ids.Values() {
		if _, err := json.Number(id).Int64(); err != nil {
			t.Errorf("zone id %q is not numeric", id)
		}
	}
	if !it.Requirements.Get(v1alpha1.LabelCountry).Has("de") {
		t.Errorf("country = %v", it.Requirements.Get(v1alpha1.LabelCountry).Values())
	}
	// Both capacity types exist at GCP.
	if r := it.Requirements.Get("karpenter.sh/capacity-type"); !r.Has("spot") || !r.Has("on-demand") {
		t.Errorf("capacity types = %v", r.Values())
	}
}

func TestRegionAllowListAcceptsAliasesAndIDs(t *testing.T) {
	for _, region := range []string{"europe-west3", "1300"} {
		c, _ := refreshed(t, catalog.Scope{"gcp": {region}}, "gcp")
		if its := all(t, c, catalog.Filter{}); len(its) < 100 {
			t.Errorf("region %q: %d types", region, len(its))
		}
	}
	// A region Keeper does not know is ignored; nothing is read for it.
	c, _ := refreshed(t, catalog.Scope{"hcloud": {"mars-1"}})
	if its := all(t, c, catalog.Filter{}); len(its) != 0 {
		t.Errorf("unknown region: %d types", len(its))
	}
}

func TestUnusableServersAreDropped(t *testing.T) {
	c, _ := refreshed(t, catalog.Scope{"aws": {"us-east-1"}}, "aws")
	its := all(t, c, catalog.Filter{})
	// Architectures Kubernetes does not know are not offered, and no offering
	// is free (TestInactiveAndRetiredServersAreNotOfferedEvenWithPrices covers
	// the server statuses).
	for _, it := range its {
		if a := it.Requirements.Get(corev1.LabelArchStable); !a.Has("amd64") && !a.Has("arm64") {
			t.Errorf("%s: arch %v", it.Name, a.Values())
		}
		for _, o := range it.Offerings {
			if o.Price <= 0 {
				t.Errorf("%s has an offering priced %v", it.Name, o.Price)
			}
		}
	}
	for _, name := range []string{"aws.t3a.small", "aws.m7i.large", "aws.c7g.xlarge", "aws.g5.24xlarge"} {
		if byName(its, name) == nil {
			t.Errorf("%s is missing", name)
		}
	}
}

// Retiring types stay in the catalog (overview 5.1). The snapshot may also hold
// servers of any other status (inactive, retired); the loader drops them.
func TestPlannedForRetirementServersAreKept(t *testing.T) {
	rows := catalogtest.Rows[keeper.TableServer](t, "server/gcp")
	data, err := catalogtest.Source(t).Load(t.Context(), catalog.Request{Scope: catalog.Scope{"gcp": {"europe-west3"}}})
	if err != nil {
		t.Fatal(err)
	}
	have := map[string]bool{}
	for _, s := range data.Servers {
		have[s.APIReference] = true
	}
	planned := 0
	for i := range rows {
		r := &rows[i]
		switch r.Status {
		case "planned-for-retirement":
			planned++
			if !have[r.APIReference] {
				t.Errorf("%s (planned for retirement) was dropped", r.APIReference)
			}
		case "active":
		default:
			if have[r.APIReference] {
				t.Errorf("%s (%s) was loaded", r.APIReference, r.Status)
			}
		}
	}
	if planned == 0 {
		t.Fatal("the snapshot has no planned-for-retirement gcp server")
	}
}

// Keeper's server tables hold inactive and retired servers too, and their
// price rows stay active: the loader drops the servers, and prices of a server
// that is not loaded (or not in the table at all) offer nothing.
func TestInactiveAndRetiredServersAreNotOfferedEvenWithPrices(t *testing.T) {
	scope := catalog.Scope{"gcp": {"europe-west3"}}
	req := catalog.Request{Scope: scope}
	rows := catalogtest.Rows[keeper.TableServer](t, "server/gcp")
	prices := catalogtest.Rows[serverPriceRow](t, "server_price/gcp")

	// Pick four servers with an on-demand and a spot price in the region.
	base, err := catalogtest.Source(t).Load(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	types := map[string]map[string]bool{}
	for _, p := range base.Prices {
		if types[p.ServerID] == nil {
			types[p.ServerID] = map[string]bool{}
		}
		types[p.ServerID][p.CapacityType] = true
	}
	var picked []*keeper.TableServer
	for i := range rows {
		if m := types[rows[i].ServerID]; m[model.CapacityOnDemand] && m[model.CapacitySpot] && len(picked) < 4 {
			picked = append(picked, &rows[i])
		}
	}
	if len(picked) < 4 {
		t.Fatalf("only %d gcp servers have both prices", len(picked))
	}
	picked[0].Status, picked[1].Status, picked[2].Status, picked[3].Status =
		"active", "planned-for-retirement", "inactive", "retired"
	offered := map[string]bool{picked[0].APIReference: true, picked[1].APIReference: true}

	// A price row of a server that is not in the table.
	orphan := prices[0]
	orphan.ServerID = "no-such-server"
	prices = append(prices, orphan)

	e := newKeeperEnv(t)
	if err := e.H.AddHash(catalogtest.NewHash, map[string][]byte{
		"server/gcp":       catalogtest.Columns(t, rows),
		"server_price/gcp": catalogtest.Columns(t, prices),
	}); err != nil {
		t.Fatal(err)
	}
	if err := e.H.SetCurrent(catalogtest.NewHash); err != nil {
		t.Fatal(err)
	}
	src := catalogtest.SourceAt(e.URL)

	data, err := src.Load(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	loaded := map[string]bool{}
	for _, s := range data.Servers {
		loaded[s.APIReference] = true
	}
	for _, s := range picked {
		if loaded[s.APIReference] != offered[s.APIReference] {
			t.Errorf("%s (%s): loaded = %v", s.APIReference, s.Status, loaded[s.APIReference])
		}
	}
	for _, s := range data.Servers {
		if s.ID == "no-such-server" {
			t.Error("a server was made up for the orphan price")
		}
	}

	cl := catalog.NewClass("c", scope)
	cl.FlatcarVersion = catalogtest.FlatcarVersion
	cl.Finalize()
	c := catalog.New(catalog.Options{Source: src, Facts: catalogtest.Facts(t, "gcp")})
	c.SetClasses([]catalog.Class{cl})
	if err := c.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	its := all(t, c, catalog.Filter{})
	for _, s := range picked {
		it := byName(its, "gcp."+s.APIReference)
		if offered[s.APIReference] != (it != nil) {
			t.Errorf("%s (%s): offered = %v", s.APIReference, s.Status, it != nil)
		}
		if it != nil {
			capacity := it.Requirements.Get("karpenter.sh/capacity-type")
			if !capacity.Has("spot") || !capacity.Has("on-demand") {
				t.Errorf("%s: capacity types = %v", s.APIReference, capacity.Values())
			}
		}
	}
	// Nothing else changed: the unmodified snapshot offers the same types plus
	// the two dropped ones.
	bc, _ := refreshed(t, scope, "gcp")
	if want := len(all(t, bc, catalog.Filter{})) - 2; len(its) != want || byName(its, "gcp.no-such-server") != nil {
		t.Errorf("%d types offered, want %d", len(its), want)
	}
}

// serverPriceRow is the part of a server_price row the catalog reads.
type serverPriceRow struct {
	RegionID        string  `json:"region_id"`
	ZoneID          string  `json:"zone_id"`
	ServerID        string  `json:"server_id"`
	OperatingSystem string  `json:"operating_system"`
	Allocation      string  `json:"allocation"`
	Unit            string  `json:"unit"`
	Currency        string  `json:"currency"`
	Status          string  `json:"status"`
	Price           float64 `json:"price"`
}

// A server's compatible_storage_ids become the names of the vendor's storage
// types (GCP ids are numbers, Azure ids are names).
func TestServersCarryCompatibleStorageNames(t *testing.T) {
	data, err := catalogtest.Source(t).Load(t.Context(), catalog.Request{
		Scope: catalog.Scope{"gcp": {"europe-west3"}, "azure": {"westeurope"}}})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string][]string{}
	for _, s := range data.Servers {
		got[s.Vendor+"/"+s.APIReference] = s.CompatibleStorage
	}
	for key, want := range map[string][]string{
		"gcp/m4-megamem-28":    {"hyperdisk-balanced"},
		"gcp/c2-standard-4":    {"pd-standard", "pd-balanced", "pd-ssd"},
		"azure/Standard_D2_v5": {"StandardSSD_LRS", "StandardSSD_ZRS", "Standard_LRS"},
	} {
		if !slices.Equal(got[key], want) {
			t.Errorf("%s: compatible storage %v, want %v", key, got[key], want)
		}
	}
}

func TestEditingAClassPrunesItsOldBuild(t *testing.T) {
	c, cl := refreshed(t, catalog.Scope{"aws": {"us-east-1"}}, "aws")
	if len(all(t, c, catalog.Filter{})) == 0 {
		t.Fatal("no types")
	}
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	for i := range 3 {
		edited := cl
		edited.MaxPods = int64(30 + i)
		edited.Finalize()
		c.SetClasses([]catalog.Class{edited})
		if len(all(t, c, catalog.Filter{})) == 0 {
			t.Fatal("no types")
		}
	}
	runtime.GC()
	runtime.ReadMemStats(&after)
	// Three edits would add three builds (~30 MiB each for one region); pruned,
	// only one stays.
	if grown := int64(after.HeapAlloc) - int64(before.HeapAlloc); grown > 25<<20 {
		t.Errorf("the heap grew by %d MiB over three edits", grown>>20)
	}
}

// A server carries Keeper's hypervisor as a label value (unknown when null or not
// recognised), and Keeper's own family next to the series that Family prefers.
func TestServerFromTableReadsTheHypervisor(t *testing.T) {
	str := func(s string) *string { return &s }
	for _, c := range []struct {
		name string
		hv   *string
		want string
	}{
		{"bare metal", str("Bare metal"), v1alpha1.HypervisorBareMetal},
		{"enum spelling", str("BARE_METAL"), v1alpha1.HypervisorBareMetal},
		{"nitro", str("Nitro"), v1alpha1.HypervisorNitro},
		{"kvm", str("KVM"), v1alpha1.HypervisorKVM},
		{"hyper-v", str("Hyper-V"), v1alpha1.HypervisorHyperV},
		{"null", nil, ""},
		{"empty", str(""), ""},
		{"unrecognised", str("QEMU"), ""},
	} {
		srv, ok := catalog.ServerFromTable(&keeper.TableServer{
			VendorID: "vultr", ServerID: "vcg-a16-6c-60g-16vram", CPUArchitecture: "x86_64", Hypervisor: c.hv,
			Family: str("Dedicated Metal GPU"), Series: str("a16"),
		})
		if !ok || srv.Hypervisor != c.want {
			t.Errorf("%s: hypervisor %q (%v), want %q", c.name, srv.Hypervisor, ok, c.want)
		}
		if srv.Family != "a16" || srv.KeeperFamily != "Dedicated Metal GPU" {
			t.Errorf("%s: family %q, Keeper family %q", c.name, srv.Family, srv.KeeperFamily)
		}
	}
}
