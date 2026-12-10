/*
This Source Code Form is subject to the terms of the Mozilla Public
License, v. 2.0. If a copy of the MPL was not distributed with this
file, You can obtain one at https://mozilla.org/MPL/2.0/.
*/

package oci_test

import (
	"context"
	"testing"
	"time"

	"github.com/go-logr/logr"
	"github.com/oracle/oci-go-sdk/v65/core"
	clocktesting "k8s.io/utils/clock/testing"

	"github.com/SpareCores/scarpenter/pkg/apis/v1alpha1"
	"github.com/SpareCores/scarpenter/pkg/vendors"
	driver "github.com/SpareCores/scarpenter/pkg/vendors/oci"
	"github.com/SpareCores/scarpenter/pkg/vendors/oci/fake"
)

const bmType = "BM.Standard.E2.64"

// bareMetal is the catalog type of a shape that Keeper says is bare metal; the
// driver decides by that, not by the name.
func bareMetal(shape string) vendors.CatalogType {
	return vendors.CatalogType{Vendor: driver.Name, APIReference: shape, Hypervisor: v1alpha1.HypervisorBareMetal,
		BootableStorage: bootable}
}

func launchableType(d *driver.Driver, it vendors.CatalogType) (why string, refused bool) {
	ok, why := d.LaunchableType(it)
	return why, !ok
}

// bareMetalRequest is request for a bare metal shape, as the cloud provider
// builds it from the labels of the catalog.
func bareMetalRequest(shape string) vendors.CreateRequest {
	req := request(shape)
	req.Type = bareMetal(shape)
	return req
}

// bareMetalEnv is a driver whose controller has the given registration timeout
// and whose region has a fixed bare metal shape.
func bareMetalEnv(t *testing.T, timeout time.Duration) *env {
	t.Helper()
	c := newCloud(t)
	c.AddShape(fake.SeedRegion, fake.FixedShape(bmType, 64, 512, "standard-e2-core-ad-count"))
	clk := clocktesting.NewFakeClock(time.Now().Truncate(time.Second))
	c.SetClock(clk.Now)
	d := driver.New(
		driver.WithClients(driver.Clients{Compute: c, Network: c, Identity: c, Limits: c}),
		driver.WithCompartment(fake.SeedCompartment), driver.WithTenancy(fake.SeedTenancy),
	)
	cfg := vendors.Config{ClusterName: testCluster, Clock: clk, Log: logr.Discard(), RegistrationTimeout: timeout}
	if err := d.Init(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
	return &env{d: d, c: c, clock: clk}
}

// A bare metal shape launches on demand, as a fixed shape without a shape
// configuration, once the registration timeout covers its boot.
func TestBareMetalLaunchesOnDemand(t *testing.T) {
	e := bareMetalEnv(t, vendors.MinBareMetalRegistrationTimeout)
	if why, refused := launchableType(e.d, bareMetal(bmType)); refused {
		t.Fatalf("LaunchableType(%s) = %q; want offered", bmType, why)
	}
	inst := e.create(t, bareMetalRequest(bmType))
	l := e.c.Launches()[0]
	if *l.Shape != bmType || l.ShapeConfig != nil || l.PreemptibleInstanceConfig != nil {
		t.Errorf("shape %q, shape config %+v, preemptible %+v", *l.Shape, l.ShapeConfig, l.PreemptibleInstanceConfig)
	}
	if inst.CapacityType != vendors.CapacityOnDemand || inst.Type != bmType {
		t.Errorf("instance %+v", inst)
	}
}

// Bare metal has no preemptible capacity: a spot request is refused before any
// launch call.
func TestBareMetalIsNeverSpot(t *testing.T) {
	e := bareMetalEnv(t, vendors.MinBareMetalRegistrationTimeout)
	req := bareMetalRequest(bmType)
	req.CapacityType = vendors.CapacitySpot
	_, err := e.d.CreateInstance(t.Context(), req)
	if !vendors.IsClass(err, vendors.Unsupported) || vendors.CodeOf(err) != driver.CodeBareMetalNoSpot {
		t.Fatalf("CreateInstance = %v; want Unsupported %s", err, driver.CodeBareMetalNoSpot)
	}
	if n := e.c.Calls("LaunchInstance"); n != 0 {
		t.Errorf("%d launch calls for a spot bare metal shape", n)
	}
}

// A registration timeout shorter than a bare metal node needs (the default of 15
// minutes included) keeps bare metal shapes out; VM shapes are not affected.
func TestBareMetalNeedsARegistrationWindow(t *testing.T) {
	for _, timeout := range []time.Duration{0, 15 * time.Minute} {
		e := bareMetalEnv(t, timeout)
		if _, refused := launchableType(e.d, bareMetal(bmType)); !refused {
			t.Errorf("timeout %s: %s is offered", timeout, bmType)
		}
		if why, refused := launchable(e.d, testType); refused {
			t.Errorf("timeout %s: %s refused: %s", timeout, testType, why)
		}
		_, err := e.d.CreateInstance(t.Context(), bareMetalRequest(bmType))
		if !vendors.IsClass(err, vendors.Unsupported) || vendors.CodeOf(err) != driver.CodeBareMetalWindow {
			t.Errorf("timeout %s: CreateInstance = %v; want Unsupported %s", timeout, err, driver.CodeBareMetalWindow)
		}
		if n := e.c.Calls("LaunchInstance"); n != 0 {
			t.Errorf("timeout %s: %d launch calls", timeout, n)
		}
	}
}

// An Ampere bare metal shape launches on demand with no launch options (the image's defaults), while an
// arm64 VM shape keeps the arm64 ones.
func TestBareMetalArm64Launch(t *testing.T) {
	const shape = "BM.Standard.A1.160"
	e := bareMetalEnv(t, vendors.MinBareMetalRegistrationTimeout)
	e.c.AddShape(fake.SeedRegion, fake.FixedShape(shape, 160, 1024, "bm-standard-a1-160-count"))
	req := bareMetalRequest(shape)
	req.Arch = "arm64"
	e.create(t, req)
	l := e.c.Launches()[0]
	if *l.Shape != shape || l.ShapeConfig != nil || l.LaunchOptions != nil {
		t.Errorf("shape %q, shape config %+v, launch options %+v", *l.Shape, l.ShapeConfig, l.LaunchOptions)
	}

	vm := request("VM.Standard.A1.Flex.4-8")
	vm.Arch, vm.IdempotencyKey, vm.Node.Name = "arm64", "uid-2", "claim-2"
	vm.Tags[vendors.TagNodeClaim] = "claim-2"
	e.create(t, vm)
	if lo := e.c.Launches()[1].LaunchOptions; lo == nil || lo.Firmware != core.LaunchOptionsFirmwareUefi64 {
		t.Errorf("arm64 VM launch options %+v, want UEFI_64", lo)
	}
}

// Keeper's hypervisor decides: a BM-named shape that Keeper calls kvm is not held
// to the window, one Keeper calls bare metal is whatever it is named, and with no
// hypervisor the BM. prefix is the fail-safe.
func TestBareMetalIsKeepersDecision(t *testing.T) {
	e := bareMetalEnv(t, 0)
	notBM := vendors.CatalogType{Vendor: driver.Name, APIReference: bmType, Hypervisor: v1alpha1.HypervisorKVM,
		BootableStorage: bootable}
	if why, refused := launchableType(e.d, notBM); refused {
		t.Errorf("%s with hypervisor kvm refused: %s", bmType, why)
	}
	// With no hypervisor from Keeper the BM. prefix is the fail-safe.
	if _, refused := launchableType(e.d, vendors.CatalogType{Vendor: driver.Name, APIReference: bmType,
		BootableStorage: bootable}); !refused {
		t.Errorf("%s with no hypervisor is offered", bmType)
	}
	if _, refused := launchableType(e.d, bareMetal(testType)); !refused {
		t.Errorf("%s with hypervisor bare-metal is offered", testType)
	}
}
