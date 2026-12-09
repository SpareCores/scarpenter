/*
This Source Code Form is subject to the terms of the Mozilla Public
License, v. 2.0. If a copy of the MPL was not distributed with this
file, You can obtain one at https://mozilla.org/MPL/2.0/.
*/

package upcloud_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/UpCloudLtd/upcloud-go-api/v8/upcloud"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/SpareCores/scarpenter/pkg/apis/v1alpha1"
	"github.com/SpareCores/scarpenter/pkg/apis/v1alpha1/common"
	ucapi "github.com/SpareCores/scarpenter/pkg/apis/v1alpha1/upcloud"
	"github.com/SpareCores/scarpenter/pkg/options"
	"github.com/SpareCores/scarpenter/pkg/vendors"
	uc "github.com/SpareCores/scarpenter/pkg/vendors/upcloud"
)

func imageReq(zone string) vendors.ImageRequest {
	return vendors.ImageRequest{Region: zone, Arch: "amd64", Channel: "stable", Version: testVersion}
}

func TestResolveImageFindsTheConventionAndReportsTheTemplateSize(t *testing.T) {
	e := newEnv(t, envOptions{})
	img, err := e.d.ResolveImage(e.ctx(), imageReq(testZone))
	if err != nil {
		t.Fatal(err)
	}
	if img.Ref != e.template(testZone) || img.Version != testVersion || img.Channel != "stable" || img.RootDiskBytes != 10<<30 {
		t.Errorf("image %+v", img)
	}
	_, err = e.d.ResolveImage(e.ctx(), imageReq("de-fra1"))
	if !vendors.IsClass(err, vendors.NotFound) || !strings.Contains(err.Error(), "import the Flatcar template for "+testVersion) {
		t.Errorf("a zone without a template: %v", err)
	}
	other := imageReq(testZone)
	other.Version = "4500.1.0"
	if _, err := e.d.ResolveImage(e.ctx(), other); !vendors.IsClass(err, vendors.NotFound) {
		t.Errorf("another release (no template of it): %v", err)
	}
	arm := imageReq(testZone)
	arm.Arch = "arm64"
	if _, err := e.d.ResolveImage(e.ctx(), arm); !vendors.IsClass(err, vendors.Unsupported) {
		t.Errorf("arm64 by default: %v", err)
	}
}

func TestATemplateOfAnotherTierIsTheSiblingOfTheSameRelease(t *testing.T) {
	e := newEnv(t, envOptions{})
	std := e.f.AddTemplate(testZone, "flatcar-stable-"+testVersion+"-amd64-standard", upcloud.StorageTierStandard, 10,
		flatcarLabels(upcloud.StorageTierStandard, testVersion))
	max := e.template(testZone)
	img, err := e.d.ResolveImage(e.ctx(), imageReq(testZone))
	if err != nil || img.Ref != max {
		t.Fatalf("both tiers: %+v, %v; want the MaxIOPS one %s", img, err, max)
	}
	// A STARTER plan includes Standard storage: its default disk takes the Standard
	// template, a PREMIUM plan the MaxIOPS one; both come from the one image.
	for plan, want := range map[string]string{"STARTER-1xCPU-1GB": upcloud.StorageTierStandard, testType: upcloud.StorageTierMaxIOPS} {
		req := e.request("n-"+strings.ToLower(plan[:4]), plan)
		req.Image.Ref = img.Ref
		inst, err := e.d.CreateInstance(e.ctx(), req)
		if err != nil {
			t.Fatalf("%s: %v", plan, err)
		}
		srv, _ := e.f.Server(inst.Ref.ID())
		if got := srv.StorageDevices[0].Tier; got != want {
			t.Errorf("%s: root tier %s, want %s", plan, got, want)
		}
	}
	// An explicit tier picks the sibling too.
	req := e.request("n-explicit", testType)
	req.Image.Ref = img.Ref
	req.Settings = settings(t, e.d, `{"storage":{"root":{"tier":"standard"}}}`, defaultNet(), nil, options.Selection{})
	inst, err := e.d.CreateInstance(e.ctx(), req)
	if err != nil {
		t.Fatal(err)
	}
	if srv, _ := e.f.Server(inst.Ref.ID()); srv.StorageDevices[0].Tier != upcloud.StorageTierStandard {
		t.Errorf("explicit standard root: %+v", srv.StorageDevices)
	}
	_ = std
	// Two templates of one tier are ambiguous under the default select.
	e.f.AddTemplate(testZone, "second", upcloud.StorageTierMaxIOPS, 10, flatcarLabels(upcloud.StorageTierMaxIOPS, testVersion))
	if _, err := e.d.ResolveImage(e.ctx(), imageReq(testZone)); vendors.CodeOf(err) != "ImageAmbiguous" {
		t.Errorf("two MaxIOPS templates: %v", err)
	}
}

func TestATierWithoutATemplateIsUnsupportedAndSaysWhatToImport(t *testing.T) {
	e := newEnv(t, envOptions{})
	if _, err := e.d.ResolveImage(e.ctx(), imageReq(testZone)); err != nil {
		t.Fatal(err)
	}
	req := e.request("n1", testType)
	req.Settings = settings(t, e.d, `{"storage":{"root":{"tier":"standard"}}}`, defaultNet(), nil, options.Selection{})
	_, err := e.d.CreateInstance(e.ctx(), req)
	if vendors.CodeOf(err) != "TierMismatch" || !vendors.IsClass(err, vendors.Unsupported) || !strings.Contains(err.Error(), "flatcar-tier") {
		t.Errorf("a Standard root without a Standard template: %v", err)
	}
	// Supported now knows the tiers of the zone: a Standard profile is left out.
	p := vendors.Profiles{vendors.ProfileStorage: {
		"std": []byte(`{"root":{"tier":"standard"}}`), "max": []byte(`{"root":{"tier":"maxiops","size":"30Gi"}}`),
		"huge": []byte(`{"root":{"size":"2000Gi"}}`), "many": []byte(`{"data":[{"name":"a","tier":"hdd","size":"10Gi","mountPath":"/a"},` +
			`{"name":"b","tier":"hdd","size":"10Gi","mountPath":"/b"},{"name":"c","tier":"hdd","size":"10Gi","mountPath":"/c"},` +
			`{"name":"d","tier":"hdd","size":"10Gi","mountPath":"/d"}]}`),
		"small": []byte(`{"data":[{"name":"a","tier":"hdd","size":"5Gi","mountPath":"/a"}]}`),
		"bad":   []byte(`{"root":`),
	}}
	got := e.d.Supported(vendors.CatalogType{APIReference: testType}, testZone, p)
	if g := got[vendors.ProfileStorage]; len(g) != 1 || g[0] != "max" {
		t.Errorf("Supported = %v, want only the maxiops profile", got)
	}
	// A zone whose templates are unknown offers every tier.
	if g := e.d.Supported(vendors.CatalogType{}, "de-fra1", vendors.Profiles{vendors.ProfileStorage: {
		"std": []byte(`{"root":{"tier":"standard"}}`)}}); len(g[vendors.ProfileStorage]) != 1 {
		t.Errorf("an unknown zone: %v", g)
	}
	if g := e.d.Supported(vendors.CatalogType{}, testZone, vendors.Profiles{vendors.ProfilePlacement: {
		"ok": []byte(`{"serverGroup":{"antiAffinity":"strict"}}`), "none": []byte(`{}`), "bad": []byte(`[`),
	}}); len(g[vendors.ProfilePlacement]) != 1 {
		t.Errorf("placement profiles: %v", g)
	}
}

func TestImageSelectorsByIDsTagsAndFilters(t *testing.T) {
	e := newEnv(t, envOptions{})
	std := e.f.AddTemplate(testZone, "other-standard", upcloud.StorageTierStandard, 10,
		map[string]string{uc.LabelFlatcarChannel: "stable", uc.LabelFlatcarVersion: testVersion, "mine": "yes"})
	req := imageReq(testZone)
	req.Use = vendors.UseRef{Tags: map[string]string{"mine": "yes"}, Filters: []common.ResourceFilter{
		{Name: uc.FilterTier, Values: []string{"standard"}}, {Name: uc.FilterTemplateType, Values: []string{"native"}},
	}}
	img, err := e.d.ResolveImage(e.ctx(), req)
	if err != nil || img.Ref != std {
		t.Fatalf("by tag and tier filter: %+v, %v", img, err)
	}
	req.Use.Filters = []common.ResourceFilter{{Name: uc.FilterTier, Values: []string{"maxiops"}}}
	if _, err := e.d.ResolveImage(e.ctx(), req); !vendors.IsClass(err, vendors.NotFound) {
		t.Errorf("a tier filter that excludes it: %v", err)
	}
	req.Use = vendors.UseRef{IDs: []string{std}, Select: common.SelectAll}
	if _, err := e.d.ResolveImage(e.ctx(), req); !vendors.IsClass(err, vendors.Fatal) {
		t.Errorf("select all: %v", err)
	}
	req.Use = vendors.UseRef{IDs: []string{std}, Match: common.ResourceMatch{Architecture: []string{"arm64"}}}
	if _, err := e.d.ResolveImage(e.ctx(), req); !vendors.IsClass(err, vendors.NotFound) {
		t.Errorf("an architecture that excludes it: %v", err)
	}
}

// Every selector, not only the label convention, gives amd64 templates only:
// arm64 is Unsupported, a template labelled with another architecture never
// matches, and a launch from such a template is refused.
func TestEverySelectorRejectsOtherArchitectures(t *testing.T) {
	e := newEnv(t, envOptions{})
	armLabels := flatcarLabels(upcloud.StorageTierMaxIOPS, testVersion)
	armLabels[uc.LabelFlatcarArch] = "arm64"
	armLabels["mine"] = "arm"
	arm := e.f.AddTemplate(testZone, "flatcar-arm64", upcloud.StorageTierMaxIOPS, 10, armLabels)
	for name, use := range map[string]vendors.UseRef{
		"by ID":   {IDs: []string{arm}},
		"by tags": {Tags: map[string]string{"mine": "arm"}},
	} {
		req := imageReq(testZone)
		req.Use = use
		if img, err := e.d.ResolveImage(e.ctx(), req); !vendors.IsClass(err, vendors.NotFound) {
			t.Errorf("%s, an arm64 template for amd64: %+v, %v; want NotFound", name, img, err)
		}
		req.Arch = "arm64"
		if img, err := e.d.ResolveImage(e.ctx(), req); !vendors.IsClass(err, vendors.Unsupported) {
			t.Errorf("%s, arm64: %+v, %v; want Unsupported", name, img, err)
		}
	}
	req := e.request("n-arm", testType)
	req.Image.Ref = arm
	if _, err := e.d.CreateInstance(e.ctx(), req); !vendors.IsClass(err, vendors.Unsupported) ||
		!strings.Contains(err.Error(), "x86_64") {
		t.Errorf("a launch from an arm64 template: %v, want Unsupported", err)
	}
}

func class(version string, regions []string, images *common.Resource) *v1alpha1.SCNodeClass {
	return &v1alpha1.SCNodeClass{
		ObjectMeta: metav1.ObjectMeta{Name: "class"},
		Spec: v1alpha1.SCNodeClassSpec{
			Flatcar: v1alpha1.FlatcarSpec{Channel: "stable", Version: version},
			Vendors: v1alpha1.VendorBlocks{UpCloud: &ucapi.Settings{Regions: regions, Resources: &ucapi.Resources{Images: images}}},
		},
	}
}

func TestReportImagesNamesTheZonesWithoutATemplate(t *testing.T) {
	e := newEnv(t, envOptions{})
	st, err := e.d.ReportImages(e.ctx(), class(testVersion, nil, nil))
	if err != nil || len(st) != 3 {
		t.Fatalf("ReportImages = %v, %v", st, err)
	}
	for _, s := range st {
		switch s.Region {
		case testZone:
			if !s.Ready || s.Ref != e.template(testZone) || s.Arch != "amd64" {
				t.Errorf("%+v", s)
			}
		default:
			if s.Ready || !strings.Contains(s.Message, "import the Flatcar template") {
				t.Errorf("%+v", s)
			}
		}
	}
	// A listed zone only, and a template that says another release.
	e.f.AddTemplate("de-fra1", "old", upcloud.StorageTierMaxIOPS, 10, flatcarLabels(upcloud.StorageTierMaxIOPS, "4500.1.0"))
	nc := class(testVersion, []string{"de-fra1"}, &common.Resource{Use: &common.ResourceUse{
		Tags: map[string]string{uc.LabelImage: "flatcar"},
	}})
	st, err = e.d.ReportImages(e.ctx(), nc)
	if err != nil || len(st) != 1 || st[0].Ready || st[0].Reason != vendors.CodeImageVersionMismatch {
		t.Errorf("a template of another release: %v, %v", st, err)
	}
	bad := class(testVersion, []string{testZone}, &common.Resource{Use: &common.ResourceUse{Name: "x-{nope}"}})
	if st, err := e.d.ReportImages(e.ctx(), bad); err != nil || len(st) != 1 || st[0].Ready || st[0].Message == "" {
		t.Errorf("a selector that does not build: %v, %v", st, err)
	}
	e.f.InjectCode("GetStorages", "AUTHENTICATION_FAILED", 401, 1)
	if _, err := e.d.ReportImages(e.ctx(), class(testVersion, nil, nil)); err == nil {
		t.Error("a failed list did not fail the report")
	}
}

func TestATemplateThatIsNotOnlineIsNotReady(t *testing.T) {
	e := newEnv(t, envOptions{})
	e.f.SetStorageState(e.template(testZone), upcloud.StorageStateMaintenance)
	if _, err := e.d.ResolveImage(e.ctx(), imageReq(testZone)); !vendors.IsClass(err, vendors.NotFound) {
		t.Errorf("a template in maintenance: %v", err)
	}
	e.f.SetStorageState(e.template(testZone), upcloud.StorageStateError)
	if _, err := e.d.ResolveImage(e.ctx(), imageReq(testZone)); !vendors.IsClass(err, vendors.NotFound) {
		t.Errorf("a template in error: %v", err)
	}
}

// The root tier comes from Keeper's bootable list: a pinned tier must be
// bootable; without one it is the plan's included tier, then MaxIOPS, Standard
// and HDD, among the tiers the plan boots from and a template of the release
// exists for. A bootable tier without a template is TierMismatch (with the hint
// to import one), a tier the plan cannot boot from is NotBootable.
func TestRootTierFollowsKeepersBootableList(t *testing.T) {
	e := newEnv(t, envOptions{})
	e.f.AddTemplate(testZone, "flatcar-stable-"+testVersion+"-amd64-standard", upcloud.StorageTierStandard, 10,
		flatcarLabels(upcloud.StorageTierStandard, testVersion))
	img, err := e.d.ResolveImage(e.ctx(), imageReq(testZone))
	if err != nil {
		t.Fatal(err)
	}
	const starter = "STARTER-1xCPU-1GB" // the included disk is Standard
	all := []string{"hdd", "standard", "maxiops"}
	n := 0
	launch := func(plan string, bootable []string, raw string) (string, error) {
		n++
		req := e.request(fmt.Sprintf("n-%d", n), plan)
		req.Image.Ref = img.Ref
		req.Type.BootableStorage = bootable
		if raw != "" {
			req.Settings = settings(t, e.d, raw, defaultNet(), nil, options.Selection{})
		}
		inst, err := e.d.CreateInstance(e.ctx(), req)
		if err != nil {
			return "", err
		}
		srv, _ := e.f.Server(inst.Ref.ID())
		return srv.StorageDevices[0].Tier, nil
	}
	for name, tc := range map[string]struct {
		plan     string
		bootable []string
		raw      string
		tier     string
	}{
		"the included MaxIOPS":             {testType, all, "", upcloud.StorageTierMaxIOPS},
		"the included Standard, all tiers": {starter, all, "", upcloud.StorageTierStandard},
		"standard and hdd":                 {testType, []string{"standard", "hdd"}, "", upcloud.StorageTierStandard},
		"a pinned bootable tier":           {testType, []string{"maxiops", "standard"}, `{"storage":{"root":{"tier":"standard"}}}`, upcloud.StorageTierStandard},
	} {
		if got, err := launch(tc.plan, tc.bootable, tc.raw); err != nil || got != tc.tier {
			t.Errorf("%s: tier %q, %v; want %s", name, got, err, tc.tier)
		}
	}
	for name, tc := range map[string]struct {
		bootable []string
		raw      string
		code     string
	}{
		"a pinned tier Keeper does not list": {[]string{"maxiops"}, `{"storage":{"root":{"tier":"standard"}}}`, vendors.CodeNotBootable},
		"hdd only, no hdd template":          {[]string{"hdd"}, "", "TierMismatch"},
		"a pinned hdd root, no template":     {all, `{"storage":{"root":{"tier":"hdd"}}}`, "TierMismatch"},
		"no data":                            {nil, "", vendors.CodeNotBootable},
		"nothing bootable":                   {[]string{}, "", vendors.CodeNotBootable},
	} {
		_, err := launch(testType, tc.bootable, tc.raw)
		if !vendors.IsClass(err, vendors.Unsupported) || vendors.CodeOf(err) != tc.code {
			t.Errorf("%s: %v, want Unsupported %s", name, err, tc.code)
		}
	}
	// An HDD root is a valid NodeClass setting and boots when there is a template.
	nc := class(testVersion, nil, nil)
	nc.Spec.Vendors.UpCloud.Storage = &ucapi.Storage{Root: &ucapi.RootVolume{Tier: "hdd"}}
	if err := e.d.ValidateNodeClass(e.ctx(), nc); err != nil {
		t.Errorf("an hdd root is refused by validation: %v", err)
	}
	e.f.AddTemplate(testZone, "flatcar-stable-"+testVersion+"-amd64-hdd", upcloud.StorageTierHDD, 10,
		flatcarLabels(upcloud.StorageTierHDD, testVersion))
	if _, err := e.d.ResolveImage(e.ctx(), imageReq(testZone)); err != nil { // the driver reads the templates here
		t.Fatal(err)
	}
	if got, err := launch(testType, all, `{"storage":{"root":{"tier":"hdd"}}}`); err != nil || got != upcloud.StorageTierHDD {
		t.Errorf("an hdd root with a template: tier %q, %v", got, err)
	}
	if ok, why := e.d.LaunchableType(vendors.CatalogType{APIReference: testType}); ok || why == "" {
		t.Errorf("null bootable data: %v %q", ok, why)
	}
	if ok, why := e.d.LaunchableType(vendors.CatalogType{APIReference: testType, BootableStorage: []string{}}); ok || why == "" {
		t.Errorf("an empty bootable list: %v %q", ok, why)
	}
	hdd := settings(t, e.d, `{"storage":{"root":{"tier":"hdd"}}}`, defaultNet(), nil, options.Selection{})
	it := vendors.CatalogType{APIReference: testType, BootableStorage: []string{"maxiops", "standard"}}
	if e.d.UnsupportedSettings(hdd, it) == "" {
		t.Error("a pinned hdd root on a plan that does not boot from hdd")
	}
}

// The default tier has no fallback: without a template of it the launch is
// TierMismatch, and the hint to use the resolved template's tier is only given
// when the plan can boot from it.
func TestDefaultTierNeedsItsTemplate(t *testing.T) {
	e := newEnv(t, envOptions{}) // a MaxIOPS template only
	img, err := e.d.ResolveImage(e.ctx(), imageReq(testZone))
	if err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		plan     string
		bootable []string
		hint     bool
	}{
		"Standard included, no Standard template": {"STARTER-1xCPU-1GB", []string{"maxiops", "standard", "hdd"}, true},
		"MaxIOPS is no tier the plan boots from":  {testType, []string{"standard", "hdd"}, false},
	} {
		req := e.request("n-"+strings.ToLower(tc.plan[:4]), tc.plan)
		req.Image.Ref = img.Ref
		req.Type.BootableStorage = tc.bootable
		_, err := e.d.CreateInstance(e.ctx(), req)
		if !vendors.IsClass(err, vendors.Unsupported) || vendors.CodeOf(err) != "TierMismatch" {
			t.Errorf("%s: %v, want Unsupported TierMismatch", name, err)
			continue
		}
		if got := strings.Contains(err.Error(), "set storage.root.tier to maxiops"); got != tc.hint {
			t.Errorf("%s: the hint to use maxiops is %v, want %v: %v", name, got, tc.hint, err)
		}
	}
}
