/*
This Source Code Form is subject to the terms of the Mozilla Public
License, v. 2.0. If a copy of the MPL was not distributed with this
file, You can obtain one at https://mozilla.org/MPL/2.0/.
*/

package aws_test

import (
	"context"
	"testing"
	"time"

	"github.com/SpareCores/scarpenter/pkg/apis/v1alpha1"
	"github.com/SpareCores/scarpenter/pkg/vendors"
	"github.com/SpareCores/scarpenter/pkg/vendors/aws/fake"
)

const metalType = "c5.metal"

func metalEnv(t *testing.T, registrationTimeout time.Duration) *env {
	t.Helper()
	return newEnv(t, envOptions{
		types:               []fake.InstanceType{{Name: metalType, VCPUs: 96}, {Name: "m7i.large", VCPUs: 2}},
		registrationTimeout: registrationTimeout,
	})
}

// request of a type that Keeper says is bare metal, as the cloud provider builds
// it from the labels of the catalog.
func metalRequest(capacity string) vendors.CreateRequest {
	req := request(testRegion, testZone, metalType, capacity)
	req.Type = vendors.CatalogType{Vendor: "aws", APIReference: metalType, Hypervisor: v1alpha1.HypervisorBareMetal, BootableStorage: bootable}
	return req
}

// A bare metal type (Keeper's hypervisor) is offered and launched only while the
// registration timeout covers its boot; the default of 15 minutes does not.
func TestBareMetalNeedsARegistrationWindow(t *testing.T) {
	it := vendors.CatalogType{Vendor: "aws", APIReference: metalType, Hypervisor: v1alpha1.HypervisorBareMetal, BootableStorage: bootable}
	for _, c := range []struct {
		timeout time.Duration
		ok      bool
	}{
		{0, false},
		{15 * time.Minute, false},
		{vendors.MinBareMetalRegistrationTimeout - time.Second, false},
		{vendors.MinBareMetalRegistrationTimeout, true},
	} {
		e := metalEnv(t, c.timeout)
		if ok, why := e.d.LaunchableType(it); ok != c.ok || (!ok && why == "") {
			t.Errorf("timeout %s: LaunchableType = %v %q, want %v", c.timeout, ok, why, c.ok)
		}
		_, err := e.d.CreateInstance(context.Background(), metalRequest(vendors.CapacityOnDemand))
		if c.ok != (err == nil) || (err != nil && !vendors.IsClass(err, vendors.Unsupported)) {
			t.Errorf("timeout %s: CreateInstance = %v", c.timeout, err)
		}
	}
}

// Other types are not held to the window, and neither is a type Keeper has no
// bare metal hypervisor for, whatever its name. Bare metal can be spot on AWS.
func TestBareMetalWindowFollowsKeeperAndAllowsSpot(t *testing.T) {
	e := metalEnv(t, 0)
	for _, h := range []string{"", v1alpha1.HypervisorNitro, v1alpha1.HypervisorXen} {
		it := vendors.CatalogType{Vendor: "aws", APIReference: metalType, Hypervisor: h, BootableStorage: bootable}
		if ok, why := e.d.LaunchableType(it); !ok {
			t.Errorf("hypervisor %q refused: %s", h, why)
		}
	}
	req := request(testRegion, testZone, "m7i.large", vendors.CapacityOnDemand)
	req.Type = vendors.CatalogType{Vendor: "aws", APIReference: "m7i.large", Hypervisor: v1alpha1.HypervisorNitro, BootableStorage: bootable}
	if _, err := e.d.CreateInstance(context.Background(), req); err != nil {
		t.Errorf("a Nitro type: %v", err)
	}

	e = metalEnv(t, vendors.MinBareMetalRegistrationTimeout)
	if _, err := e.d.CreateInstance(context.Background(), metalRequest(vendors.CapacitySpot)); err != nil {
		t.Errorf("a spot bare metal launch: %v", err)
	}
}
