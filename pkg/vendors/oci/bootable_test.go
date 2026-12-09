/*
This Source Code Form is subject to the terms of the Mozilla Public
License, v. 2.0. If a copy of the MPL was not distributed with this
file, You can obtain one at https://mozilla.org/MPL/2.0/.
*/

package oci_test

import (
	"encoding/json"
	"testing"

	"github.com/SpareCores/scarpenter/pkg/vendors"
)

// The performance level of the boot volume must be one Keeper lists as bootable
// for the shape; no data is not launchable.
func TestBootVolumeLevelMustBeBootable(t *testing.T) {
	e := newEnv(t)
	level := func(l string) vendors.VendorSettings {
		return vendors.VendorSettings{Raw: json.RawMessage(`{"storage":{"root":{"performance":"` + l + `"}}}`)}
	}
	balanced := vendors.CatalogType{Vendor: "oci", APIReference: testType, BootableStorage: []string{"balanced", "lower-cost"}}
	for name, tc := range map[string]struct {
		s    vendors.VendorSettings
		want bool
	}{
		"the default":                    {e.d.Defaults(), true},
		"a pinned level Keeper omits":    {level("higher-performance"), false},
		"ultra-high-performance omitted": {level("ultra-high-performance"), false},
	} {
		if got := e.d.UnsupportedSettings(tc.s, balanced) == ""; got != tc.want {
			t.Errorf("%s: SupportsSettings = %v, want %v", name, got, tc.want)
		}
	}
	// lower-cost is no boot volume level of the driver: ignored, never chosen.
	if e.d.UnsupportedSettings(e.d.Defaults(), vendors.CatalogType{BootableStorage: []string{"lower-cost"}}) == "" {
		t.Error("the default balanced level on a shape that lists lower-cost only")
	}
	if ok, why := e.d.LaunchableType(vendors.CatalogType{Vendor: "oci", APIReference: testType}); ok || why == "" {
		t.Errorf("null bootable data: %v %q", ok, why)
	}

	req := request(testType)
	req.Type.BootableStorage = []string{"balanced"}
	req.Settings = level("higher-performance")
	if _, err := e.d.CreateInstance(t.Context(), req); vendors.CodeOf(err) != vendors.CodeNotBootable || !vendors.IsClass(err, vendors.Unsupported) {
		t.Errorf("a level Keeper omits: %v", err)
	}
	req.Type.BootableStorage = nil
	req.Settings = e.d.Defaults()
	if _, err := e.d.CreateInstance(t.Context(), req); vendors.CodeOf(err) != vendors.CodeNotBootable {
		t.Errorf("no data: %v", err)
	}
}
