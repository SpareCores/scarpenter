/*
This Source Code Form is subject to the terms of the Mozilla Public
License, v. 2.0. If a copy of the MPL was not distributed with this
file, You can obtain one at https://mozilla.org/MPL/2.0/.
*/

package catalog

import (
	"bytes"
	"compress/gzip"
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/go-logr/logr"
	"github.com/go-logr/logr/funcr"

	keeper "github.com/SpareCores/sc-keeper-go"

	"github.com/SpareCores/scarpenter/pkg/catalog/model"
)

// fakeFiles is a snapshot of small columnar files of one vendor.
type fakeFiles struct {
	files map[string][]byte
	log   logr.Logger
}

func newFakeFiles(t *testing.T, vendor string, log logr.Logger, server string) fakeFiles {
	t.Helper()
	gz := func(body string) []byte {
		var b bytes.Buffer
		zw := gzip.NewWriter(&b)
		if _, err := zw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
		if err := zw.Close(); err != nil {
			t.Fatal(err)
		}
		return b.Bytes()
	}
	return fakeFiles{log: log, files: map[string][]byte{
		keeper.VendorTablePath("region", vendor):       gz(`{"region_id":[]}`),
		keeper.VendorTablePath("zone", vendor):         gz(`{"zone_id":[]}`),
		keeper.VendorTablePath("server_price", vendor): gz(`{"server_id":[]}`),
		keeper.VendorTablePath("storage", vendor): gz(`{"storage_id":["30007","30017","gp3"],
			"name":["pd-balanced","hyperdisk-balanced-high-availability","General Purpose"]}`),
		keeper.VendorTablePath("server", vendor): gz(server),
	}}
}

func (f fakeFiles) lookup(path string) (keeper.ManifestFile, bool) {
	_, ok := f.files[path]
	return keeper.ManifestFile{Path: path, Rows: -1}, ok
}

func (f fakeFiles) file(_ context.Context, path string) (*keeper.SnapshotBody, int, error) {
	return &keeper.SnapshotBody{Gzip: f.files[path]}, -1, nil
}

func (f fakeFiles) snapLogger() logr.Logger { return f.log }

// server rows: a list (ids, numeric ones resolved to names), [] (the local disk
// only) and null (unknown).
const bootableServers = `{
	"vendor_id": ["vx", "vx", "vx"],
	"server_id": ["a", "b", "c"],
	"api_reference": ["a", "b", "c"],
	"status": ["active", "active", "active"],
	"cpu_architecture": ["x86_64", "x86_64", "x86_64"],
	"vcpus": [2, 2, 2],
	"memory_amount": [4096, 4096, 4096],
	"compatible_storage_ids": [["30007"], [], null],
	"bootable_storage_ids": [["30007", "30017", "gp3a"], [], null]}`

func TestLoadVendorReadsBootableStorage(t *testing.T) {
	var logs []string
	log := funcr.New(func(prefix, args string) { logs = append(logs, args) }, funcr.Options{})
	var data model.Data
	if err := loadVendor(t.Context(), newFakeFiles(t, "vx", log, bootableServers), "vx", nil, &data); err != nil {
		t.Fatal(err)
	}
	got := map[string]model.Server{}
	for _, s := range data.Servers {
		got[s.APIReference] = s
	}
	if len(got) != 3 {
		t.Fatalf("%d servers", len(got))
	}
	if want := []string{"pd-balanced", "hyperdisk-balanced-high-availability", "gp3a"}; !slices.Equal(got["a"].BootableStorage, want) {
		t.Errorf("a list: %v, want %v", got["a"].BootableStorage, want)
	}
	if !slices.Equal(got["a"].CompatibleStorage, []string{"pd-balanced"}) {
		t.Errorf("compatible: %v", got["a"].CompatibleStorage)
	}
	if b := got["b"].BootableStorage; b == nil || len(b) != 0 {
		t.Errorf("[] must be empty and non-nil: %#v", b)
	}
	if c := got["c"].BootableStorage; c != nil {
		t.Errorf("null must be nil: %#v", c)
	}
	if len(logs) != 0 {
		t.Errorf("a vendor with bootable data logged: %v", logs)
	}
}

// A server table without the column (a Keeper or snapshot that predates it) is
// reported once per vendor: every type that needs a boot volume type would
// otherwise silently be NotLaunchable.
func TestLoadVendorWarnsOnceWithoutBootableColumn(t *testing.T) {
	var logs []string
	log := funcr.New(func(prefix, args string) { logs = append(logs, args) }, funcr.Options{})
	old := strings.Replace(bootableServers, `"bootable_storage_ids": [["30007", "30017", "gp3a"], [], null]`, `"x": [1, 2, 3]`, 1)
	for range 2 {
		var data model.Data
		if err := loadVendor(t.Context(), newFakeFiles(t, "vold", log, strings.ReplaceAll(old, `"vx"`, `"vold"`)), "vold", nil, &data); err != nil {
			t.Fatal(err)
		}
		if len(data.Servers) != 3 || data.Servers[0].BootableStorage != nil {
			t.Fatalf("servers = %+v", data.Servers)
		}
	}
	if len(logs) != 1 || !strings.Contains(logs[0], "bootable_storage_ids") || !strings.Contains(logs[0], "vold") {
		t.Errorf("logs = %v, want one warning naming the vendor", logs)
	}
}
