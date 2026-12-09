/*
This Source Code Form is subject to the terms of the Mozilla Public
License, v. 2.0. If a copy of the MPL was not distributed with this
file, You can obtain one at https://mozilla.org/MPL/2.0/.
*/

package ovh

import (
	"encoding/json"
	"testing"

	"github.com/SpareCores/scarpenter/pkg/vendors"
)

// A flavor boots from its local disk; only a root that boots from a Cinder
// volume needs the volume type to be one Keeper lists as bootable.
func TestBootFromVolumeNeedsABootableVolumeType(t *testing.T) {
	d := New()
	local := vendors.VendorSettings{Raw: json.RawMessage(defaultSettings)}
	volume := vendors.VendorSettings{Raw: json.RawMessage(
		`{"storage":{"root":{"bootFromVolume":{"volumeType":"high-speed","size":"64Gi"}}}}`)}
	for name, tc := range map[string]struct {
		s    vendors.VendorSettings
		it   vendors.CatalogType
		want bool
	}{
		"the local disk, no data":       {local, vendors.CatalogType{APIReference: "b3-8"}, true},
		"the local disk, bm flavor []":  {local, vendors.CatalogType{APIReference: "bm-s1", BootableStorage: []string{}}, true},
		"a bootable volume type":        {volume, vendors.CatalogType{BootableStorage: []string{"classic", "high-speed"}}, true},
		"a volume type Keeper omits":    {volume, vendors.CatalogType{BootableStorage: []string{"classic"}}, false},
		"a volume on a local-boot-only": {volume, vendors.CatalogType{BootableStorage: []string{}}, false},
		"a volume, no data":             {volume, vendors.CatalogType{}, false},
	} {
		if got := d.UnsupportedSettings(tc.s, tc.it) == ""; got != tc.want {
			t.Errorf("%s: SupportsSettings = %v, want %v", name, got, tc.want)
		}
	}
}

func TestCreateRequestRefusesANonBootableVolume(t *testing.T) {
	settings, err := ParseSettings(json.RawMessage(
		`{"storage":{"root":{"bootFromVolume":{"volumeType":"high-speed","size":"64Gi"}}}}`))
	if err != nil {
		t.Fatal(err)
	}
	for name, bootable := range map[string][]string{"omitted": {"classic"}, "empty": {}, "no data": nil} {
		r := baseRequest()
		r.Type.BootableStorage = bootable
		_, err := BuildCreateRequest(LaunchPlan{Request: r, Settings: settings, FlavorID: "f", ExternalNetworkID: "n"})
		if !vendors.IsClass(err, vendors.Unsupported) || vendors.CodeOf(err) != vendors.CodeNotBootable {
			t.Errorf("%s: %v, want Unsupported NotBootable", name, err)
		}
	}
	// The local disk boots whatever Keeper lists.
	local, _ := ParseSettings(nil)
	r := baseRequest()
	r.Type.BootableStorage = nil
	if _, err := BuildCreateRequest(LaunchPlan{Request: r, Settings: local, FlavorID: "f", ExternalNetworkID: "n"}); err != nil {
		t.Errorf("a local boot with no data: %v", err)
	}
}
