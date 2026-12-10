/*
This Source Code Form is subject to the terms of the Mozilla Public
License, v. 2.0. If a copy of the MPL was not distributed with this
file, You can obtain one at https://mozilla.org/MPL/2.0/.
*/

package aws_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/SpareCores/scarpenter/pkg/vendors"
)

// The root volume type of the resolved settings must be one Keeper lists as
// bootable for the type; types the driver does not know (gp3a) are ignored, an
// empty list boots from no EBS type and null is not launchable.
func TestRootVolumeMustBeBootable(t *testing.T) {
	e := newEnv(t, envOptions{})
	pin := func(typ string) vendors.VendorSettings {
		return vendors.VendorSettings{Raw: json.RawMessage(`{"storage":{"root":{"volumeType":"` + typ + `"}}}`)}
	}
	def := vendors.VendorSettings{Raw: json.RawMessage(`{}`)}
	m7i := vendors.CatalogType{Vendor: "aws", APIReference: testType, BootableStorage: []string{"gp2", "gp3", "gp3a", "io2"}}
	for name, tc := range map[string]struct {
		s    vendors.VendorSettings
		it   vendors.CatalogType
		want bool
	}{
		"the default gp3":                  {def, m7i, true},
		"a pinned bootable io2":            {pin("io2"), m7i, true},
		"a pinned st1":                     {pin("st1"), m7i, false},
		"a pinned sc1":                     {pin("sc1"), m7i, false},
		"a pinned type Keeper omits (io1)": {pin("io1"), m7i, false},
		"an empty list":                    {def, vendors.CatalogType{APIReference: testType, BootableStorage: []string{}}, false},
		"only adaptive volumes":            {def, vendors.CatalogType{APIReference: testType, BootableStorage: []string{"gp3a"}}, false},
	} {
		if got := e.d.UnsupportedSettings(tc.s, tc.it) == ""; got != tc.want {
			t.Errorf("%s: SupportsSettings = %v, want %v", name, got, tc.want)
		}
	}
	if ok, why := e.d.LaunchableType(vendors.CatalogType{APIReference: testType}); ok || why == "" {
		t.Errorf("null bootable data: %v %q", ok, why)
	}
	if ok, why := e.d.LaunchableType(vendors.CatalogType{APIReference: testType, BootableStorage: []string{}}); ok || why == "" {
		t.Errorf("an empty list boots from no EBS type: %v %q", ok, why)
	}
	if ok, _ := e.d.LaunchableType(m7i); !ok {
		t.Error("a type with bootable data is launchable")
	}
}

// A launch refuses a root volume the type cannot boot from, before any EC2 call.
func TestCreateRefusesANonBootableRoot(t *testing.T) {
	e := newEnv(t, envOptions{})
	req := request(testRegion, testZone, testType, vendors.CapacityOnDemand)
	req.Settings = vendors.VendorSettings{Raw: json.RawMessage(`{"storage":{"root":{"volumeType":"st1","volumeSize":"500Gi"}}}`)}
	_, err := e.d.CreateInstance(context.Background(), req)
	if !vendors.IsClass(err, vendors.Unsupported) || vendors.CodeOf(err) != vendors.CodeNotBootable {
		t.Fatalf("CreateInstance = %v, want Unsupported NotBootable", err)
	}
	req = request(testRegion, testZone, testType, vendors.CapacityOnDemand)
	req.Type.BootableStorage = nil
	if _, err := e.d.CreateInstance(context.Background(), req); vendors.CodeOf(err) != vendors.CodeNotBootable {
		t.Fatalf("null bootable data: %v", err)
	}
}
