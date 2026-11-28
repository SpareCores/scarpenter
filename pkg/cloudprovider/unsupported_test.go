//go:build scarpenter_dev

/*
This Source Code Form is subject to the terms of the Mozilla Public
License, v. 2.0. If a copy of the MPL was not distributed with this
file, You can obtain one at https://mozilla.org/MPL/2.0/.
*/

package cloudprovider_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/go-logr/logr"
	"github.com/go-logr/logr/funcr"
	corev1 "k8s.io/api/core/v1"
	karpv1 "sigs.k8s.io/karpenter/pkg/apis/v1"

	"github.com/SpareCores/scarpenter/pkg/vendors"
	fakedriver "github.com/SpareCores/scarpenter/pkg/vendors/fake"
)

// unsupportedDriver refuses every launch as Unsupported.
type unsupportedDriver struct {
	*fakedriver.Driver
	preLaunch bool
}

func (d *unsupportedDriver) CreateInstance(context.Context, vendors.CreateRequest) (*vendors.Instance, error) {
	err := error(vendors.NewError(vendors.Unsupported, "ShapeNotInAvailabilityDomain", nil))
	if d.preLaunch {
		err = vendors.AsPreLaunch(err)
	}
	return nil, err
}

// spotShapeDriver refuses a spot launch of the whole family the way OCI refuses
// a shape that cannot be preemptible.
type spotShapeDriver struct{ *fakedriver.Driver }

func (d *spotShapeDriver) CreateInstance(ctx context.Context, req vendors.CreateRequest) (*vendors.Instance, error) {
	if req.CapacityType == vendors.CapacitySpot {
		return nil, vendors.NewError(vendors.Unsupported, "InvalidParameter", nil).
			AsScoped(vendors.Scope{CapacityType: true, AllZones: true, RefPrefix: "m7i"})
	}
	return d.Driver.CreateInstance(ctx, req)
}

// A shape-wide spot refusal blocks spot of the shape in every zone and for every
// size, and leaves on-demand available everywhere.
func TestCreateShapeWideSpotRefusalBlocksSpotOfTheFamilyOnly(t *testing.T) {
	e := newEnv(t, envOptions{
		attempts: 1,
		wrap:     func(d *fakedriver.Driver) vendors.Driver { return &spotShapeDriver{Driver: d} },
	})
	types := []string{"aws.m7i.large", "aws.m7i.xlarge", "aws.c7g.large"}
	before := e.offerings(types...)
	_, _ = e.cp.Create(t.Context(), e.newClaim("claim-1", []string{"aws.m7i.large"}, with(req(karpv1.CapacityTypeLabelKey, corev1.NodeSelectorOpIn, "spot"))))
	spotBlocked, zones := 0, map[string]bool{}
	for _, o := range before {
		family := strings.HasPrefix(o.typeName, "aws.m7i.")
		got := e.un.IsUnavailable(unavailableOf(o))
		switch {
		case o.capacityType == vendors.CapacitySpot && family:
			spotBlocked++
			zones[o.zone] = true
			if !got {
				t.Errorf("spot %+v is still offered", o)
			}
		case got:
			t.Errorf("%+v was marked unavailable", o)
		}
	}
	if spotBlocked == 0 || len(zones) < 2 {
		t.Errorf("%d spot offerings of the family in %d zones were checked, want blocks in several zones", spotBlocked, len(zones))
	}
}

// absentShapeDriver refuses every launch as the shape missing from the zone, a
// pre-launch refusal that covers every size of the shape in that zone, and
// records the zones it was asked.
type absentShapeDriver struct {
	*fakedriver.Driver
	asked []string
}

func (d *absentShapeDriver) CreateInstance(_ context.Context, req vendors.CreateRequest) (*vendors.Instance, error) {
	d.asked = append(d.asked, req.InstanceType+"@"+req.Zone)
	return nil, vendors.AsPreLaunch(vendors.NewError(vendors.Unsupported, "ShapeNotInAvailabilityDomain", nil).
		AsScoped(vendors.Scope{RefPrefix: "m7i"}))
}

// A shape-scoped pre-launch refusal in one zone makes the next size of the shape
// skip that zone without a launch attempt, for the hour of the mark.
func TestCreateShapeAbsentFromZoneSkipsOtherSizes(t *testing.T) {
	var drv *absentShapeDriver
	e := newEnv(t, envOptions{
		attempts: 1,
		wrap: func(d *fakedriver.Driver) vendors.Driver {
			drv = &absentShapeDriver{Driver: d}
			return drv
		},
	})
	second := e.offerings("aws.m7i.xlarge")
	_, _ = e.cp.Create(t.Context(), e.newClaim("claim-1", []string{"aws.m7i.large"}))
	if len(drv.asked) != 1 {
		t.Fatalf("asked %v, want one attempt", drv.asked)
	}
	zone := drv.asked[0][strings.Index(drv.asked[0], "@")+1:]
	e.clock.Step(59 * time.Minute)
	var inZone int
	for _, o := range second {
		if o.zone != zone {
			if e.un.IsUnavailable(unavailableOf(o)) {
				t.Errorf("%+v in another zone is unavailable", o)
			}
			continue
		}
		inZone++
		if !e.un.IsUnavailable(unavailableOf(o)) {
			t.Errorf("%+v is still offered at 59 minutes", o)
		}
	}
	if inZone == 0 {
		t.Fatal("no offering of the second size in the attempted zone")
	}
	_, _ = e.cp.Create(t.Context(), e.newClaim("claim-2", []string{"aws.m7i.xlarge"}))
	for _, a := range drv.asked[1:] {
		if strings.HasSuffix(a, "@"+zone) {
			t.Errorf("the second size was attempted in the marked zone: %v", drv.asked)
		}
	}
	e.clock.Step(2 * time.Minute)
	for _, o := range second {
		if o.zone == zone && e.un.IsUnavailable(unavailableOf(o)) {
			t.Errorf("%+v is still unavailable after the hour", o)
		}
	}
}

// noSpotDriver refuses a spot launch the way a vendor without spot does.
type noSpotDriver struct{ *fakedriver.Driver }

func (d *noSpotDriver) CreateInstance(ctx context.Context, req vendors.CreateRequest) (*vendors.Instance, error) {
	if req.CapacityType == vendors.CapacitySpot {
		return nil, vendors.NoSpot("aws")
	}
	return d.Driver.CreateInstance(ctx, req)
}

// A spot request refused as NoSpot marks the spot offerings of the type in every
// zone: on-demand of the type stays available.
func TestCreateNoSpotMarksOnlyTheSpotOffering(t *testing.T) {
	e := newEnv(t, envOptions{
		attempts: 1,
		wrap:     func(d *fakedriver.Driver) vendors.Driver { return &noSpotDriver{Driver: d} },
	})
	before := e.offerings("aws.m7i.large")
	_, _ = e.cp.Create(t.Context(), e.newClaim("claim-1", []string{"aws.m7i.large"}, with(req(karpv1.CapacityTypeLabelKey, corev1.NodeSelectorOpIn, "spot"))))
	marked, spotOfferings := 0, 0
	for _, o := range before {
		if o.capacityType == vendors.CapacitySpot {
			spotOfferings++
		}
		if o.capacityType != vendors.CapacitySpot || !e.un.IsUnavailable(unavailableOf(o)) {
			continue
		}
		marked++
		twin := o
		twin.capacityType = vendors.CapacityOnDemand
		if e.un.IsUnavailable(unavailableOf(twin)) {
			t.Errorf("on-demand %+v was marked unavailable by a refused spot request", twin)
		}
	}
	if marked != spotOfferings || marked == 0 {
		t.Errorf("%d of %d spot offerings marked unavailable, want all", marked, spotOfferings)
	}
}

// An Unsupported mark from the driver's own pre-launch check lasts an hour; the
// vendor's explicit answer lasts a day. Each mark is logged with its code.
func TestCreateMarksPreLaunchUnsupportedForAnHour(t *testing.T) {
	for _, preLaunch := range []bool{true, false} {
		t.Run(map[bool]string{true: "pre-launch", false: "vendor"}[preLaunch], func(t *testing.T) {
			e := newEnv(t, envOptions{
				attempts: 1,
				wrap:     func(d *fakedriver.Driver) vendors.Driver { return &unsupportedDriver{Driver: d, preLaunch: preLaunch} },
			})
			target := e.offerings("aws.m7i.large")[0]
			var lines []string
			ctx := logr.NewContext(t.Context(), funcr.New(func(_, args string) { lines = append(lines, args) }, funcr.Options{}))
			_, _ = e.cp.Create(ctx, e.newClaim("claim-1", []string{"aws.m7i.large"}))
			if !e.un.IsUnavailable(unavailableOf(target)) {
				t.Fatalf("%+v was not marked unavailable", target)
			}
			var marks []string
			for _, l := range lines {
				if strings.Contains(l, "marked the offering unsupported") {
					marks = append(marks, l)
				}
			}
			if len(marks) != 1 || !strings.Contains(marks[0], `"code"="ShapeNotInAvailabilityDomain"`) {
				t.Errorf("mark lines %q, want one naming the code", marks)
			}
			e.clock.Step(61 * time.Minute)
			if got := e.un.IsUnavailable(unavailableOf(target)); got == preLaunch {
				t.Errorf("unavailable after 61 minutes = %v with preLaunch=%v", got, preLaunch)
			}
		})
	}
}
