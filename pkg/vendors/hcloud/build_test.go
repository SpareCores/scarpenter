/*
This Source Code Form is subject to the terms of the Mozilla Public
License, v. 2.0. If a copy of the MPL was not distributed with this
file, You can obtain one at https://mozilla.org/MPL/2.0/.
*/

package hcloud_test

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/apricote/hcloud-upload-image/hcloudimages/v2"
	"github.com/go-logr/logr"
	hc "github.com/hetznercloud/hcloud-go/v2/hcloud"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	clocktesting "k8s.io/utils/clock/testing"

	"github.com/SpareCores/scarpenter/pkg/apis/v1alpha1"
	"github.com/SpareCores/scarpenter/pkg/apis/v1alpha1/common"
	hcapi "github.com/SpareCores/scarpenter/pkg/apis/v1alpha1/hcloud"
	"github.com/SpareCores/scarpenter/pkg/vendors"
	"github.com/SpareCores/scarpenter/pkg/vendors/hcloud"
	"github.com/SpareCores/scarpenter/pkg/vendors/hcloud/fake"
)

// fakeUploader plays hcloud-upload-image against the fake API: it adds the
// temporary server with the build's labels, waits for the test to release it,
// and then either fails (leaving the server, as a timed-out cleanup does) or
// deletes the server and adds the snapshot.
type fakeUploader struct {
	f       *fake.Fake
	release chan error

	mu    sync.Mutex
	calls []hcloudimages.UploadOptions
}

func newFakeUploader(f *fake.Fake) *fakeUploader {
	return &fakeUploader{f: f, release: make(chan error)}
}

func (u *fakeUploader) Upload(ctx context.Context, o hcloudimages.UploadOptions) (*hc.Image, error) {
	u.mu.Lock()
	u.calls = append(u.calls, o)
	u.mu.Unlock()
	s := u.f.AddForeignServer(o.Location.Name, o.ServerType.Name, o.Labels)
	k := u.f.AddSSHKey(fmt.Sprintf("build-%d", s.ID), o.Labels)
	if err := <-u.release; err != nil {
		return nil, err
	}
	if err := u.f.DeleteSSHKey(ctx, k); err != nil {
		return nil, err
	}
	a, err := u.f.DeleteServer(ctx, s)
	if err != nil {
		return nil, err
	}
	if err := u.f.WaitForAction(ctx, a); err != nil {
		return nil, err
	}
	return u.f.AddImage(o.Architecture, o.Labels), nil
}

func (u *fakeUploader) uploads() []hcloudimages.UploadOptions {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]hcloudimages.UploadOptions(nil), u.calls...)
}

// buildEnv is a project without snapshots, a fake clock and a fake uploader.
type buildEnv struct {
	f   *fake.Fake
	clk *clocktesting.FakeClock
	up  *fakeUploader
	d   *hcloud.Driver
	nc  *v1alpha1.SCNodeClass
}

func newBuildEnv(t *testing.T, opts ...hcloud.Option) *buildEnv {
	t.Helper()
	return newBuildEnvWith(t, nil, opts...)
}

func newBuildEnvWith(t *testing.T, fakeOpts []fake.Option, opts ...hcloud.Option) *buildEnv {
	t.Helper()
	clk := clocktesting.NewFakeClock(time.Date(2026, 11, 21, 12, 0, 0, 0, time.UTC))
	f := fake.New(append([]fake.Option{fake.WithClock(clk)}, fakeOpts...)...)
	up := newFakeUploader(f)
	d := hcloud.New(append([]hcloud.Option{
		hcloud.WithAPI(f), hcloud.WithUploader(up), hcloud.WithRegisterer(nopRegisterer{}),
		hcloud.WithPrices(hcloud.StaticPrices{}),
	}, opts...)...)
	if err := d.Init(context.Background(), vendors.Config{ClusterName: "c1", Clock: clk, Log: logr.Discard()}); err != nil {
		t.Fatal(err)
	}
	nc := &v1alpha1.SCNodeClass{ObjectMeta: metav1.ObjectMeta{Name: "nc"}, Spec: v1alpha1.SCNodeClassSpec{
		Flatcar: v1alpha1.FlatcarSpec{Version: "4800.0.0"},
		Vendors: v1alpha1.VendorBlocks{HCloud: &hcapi.Settings{Regions: []string{"fsn1", "nbg1"}}},
	}}
	return &buildEnv{f: f, clk: clk, up: up, d: d, nc: nc}
}

// report returns the image status per architecture, of the first region (a
// snapshot is global; the regions can differ only for a report that races the
// end of a build).
func (e *buildEnv) report(t *testing.T) map[string]v1alpha1.ImageStatus {
	t.Helper()
	st, err := e.d.ReportImages(context.Background(), e.nc)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]v1alpha1.ImageStatus{}
	for _, s := range st {
		if _, ok := out[s.Arch]; !ok {
			out[s.Arch] = s
		}
	}
	return out
}

// waitUploads waits until the uploader has been called n times (a build
// calls it from its own goroutine).
func (e *buildEnv) waitUploads(t *testing.T, n int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for len(e.up.uploads()) != n {
		if time.Now().After(deadline) {
			t.Fatalf("%d uploads, want %d", len(e.up.uploads()), n)
		}
		time.Sleep(time.Millisecond)
	}
}

// waitFor reports until cond holds (a build finishes in its own goroutine).
func (e *buildEnv) waitFor(t *testing.T, what string, cond func(map[string]v1alpha1.ImageStatus) bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		st := e.report(t)
		if cond(st) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: %+v", what, st)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (e *buildEnv) buildServers(t *testing.T) []*hc.Server {
	t.Helper()
	e.f.Tick()
	s, err := e.f.Servers(context.Background(), hc.ServerListOpts{ListOpts: hc.ListOpts{LabelSelector: hcloud.LabelImageBuild}})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestBuildMissingSnapshots(t *testing.T) {
	e := newBuildEnv(t)
	st := e.report(t)
	e.waitUploads(t, 1)
	if st["amd64"].Ready || st["amd64"].Reason != vendors.CodeImageBuilding || !strings.Contains(st["amd64"].Message, "started") {
		t.Errorf("amd64 is being built: %+v", st["amd64"])
	}
	if st["arm64"].Reason != vendors.CodeImageBuilding || !strings.Contains(st["arm64"].Message, "waiting for the build of stable 4800.0.0 amd64") {
		t.Errorf("arm64 waits for amd64: %+v", st["arm64"])
	}
	// Reports while the build runs start nothing more.
	e.report(t)
	ups := e.up.uploads()
	if len(ups) != 1 {
		t.Fatalf("one build at a time: %d", len(ups))
	}
	o := ups[0]
	if o.Architecture != hc.ArchitectureX86 || o.ImageCompression != hcloudimages.CompressionBZ2 ||
		o.ImageURL.String() != "https://stable.release.flatcar-linux.net/amd64-usr/4800.0.0/flatcar_production_hetzner_image.bin.bz2" ||
		*o.Description != "Flatcar stable 4800.0.0 amd64" {
		t.Errorf("upload options: %+v %s", o, o.ImageURL)
	}
	want := map[string]string{"os": "flatcar", "flatcar-channel": "stable", "flatcar-version": "4800.0.0", hcloud.LabelImageBuild: "c1"}
	for k, v := range want {
		if o.Labels[k] != v {
			t.Errorf("label %s=%q, want %q", k, o.Labels[k], v)
		}
	}

	e.up.release <- nil
	e.waitFor(t, "amd64 ready, arm64 building", func(st map[string]v1alpha1.ImageStatus) bool {
		return st["amd64"].Ready && st["arm64"].Reason == vendors.CodeImageBuilding && len(e.up.uploads()) == 2
	})
	if a := e.up.uploads()[1].Architecture; a != hc.ArchitectureARM {
		t.Errorf("the second build: %s", a)
	}
	e.up.release <- nil
	e.waitFor(t, "both ready", func(st map[string]v1alpha1.ImageStatus) bool {
		return st["amd64"].Ready && st["arm64"].Ready
	})
	if s := e.buildServers(t); len(s) != 0 {
		t.Errorf("no build server is left: %v", s)
	}
}

func TestBuildFailureIsReportedSweptAndRetried(t *testing.T) {
	e := newBuildEnv(t)
	e.nc.Spec.Vendors.HCloud.Regions = []string{"hel1"}
	e.report(t)
	e.waitUploads(t, 1)
	e.up.release <- errors.New("failed to ssh into temporary server")
	e.waitFor(t, "the build failed", func(st map[string]v1alpha1.ImageStatus) bool {
		return st["amd64"].Reason == vendors.CodeImageBuildFailed
	})
	if st := e.report(t)["amd64"]; st.Ready || !strings.Contains(st.Message, "failed to ssh into temporary server") ||
		!strings.Contains(st.Message, "2026-11-21T12:15:00Z") {
		t.Errorf("the failure and the retry time: %+v", st)
	}
	// The failed build's server and key are gone; arm64 has started meanwhile.
	e.up.release <- nil
	e.waitFor(t, "arm64 ready", func(st map[string]v1alpha1.ImageStatus) bool { return st["arm64"].Ready })
	if s := e.buildServers(t); len(s) != 0 {
		t.Errorf("the failed build's server is swept: %v", s)
	}
	keys, _ := e.f.SSHKeys(context.Background(), hc.SSHKeyListOpts{ListOpts: hc.ListOpts{LabelSelector: hcloud.LabelImageBuild}})
	if len(keys) != 0 {
		t.Errorf("the failed build's key is swept: %v", keys)
	}
	// No retry before 15 minutes, then a new build.
	e.clk.Step(14 * time.Minute)
	if st := e.report(t)["amd64"]; st.Reason != vendors.CodeImageBuildFailed || len(e.up.uploads()) != 2 {
		t.Errorf("no retry yet: %+v, %d uploads", st, len(e.up.uploads()))
	}
	e.clk.Step(2 * time.Minute)
	if st := e.report(t)["amd64"]; st.Reason != vendors.CodeImageBuilding {
		t.Errorf("retried: %+v", st)
	}
	e.waitUploads(t, 3)
	e.up.release <- nil
	e.waitFor(t, "amd64 ready", func(st map[string]v1alpha1.ImageStatus) bool { return st["amd64"].Ready })
}

func TestBuildSweepsLeftoversAndRespectsOtherBuilds(t *testing.T) {
	e := newBuildEnv(t)
	release := map[string]string{"os": "flatcar", "flatcar-channel": "stable", "flatcar-version": "4800.0.0"}
	mine := map[string]string{hcloud.LabelImageBuild: "c1"}
	theirs := map[string]string{hcloud.LabelImageBuild: "c2"}
	maps.Copy(theirs, release)
	e.f.AddForeignServer("fsn1", "cx23", mine)
	e.f.AddSSHKey("mine", mine)
	other := e.f.AddForeignServer("fsn1", "cx23", theirs) // another cluster builds amd64
	e.f.AddSSHKey("theirs", theirs)
	// arm64's snapshot exists but is still being created.
	armLabels := map[string]string{hcloud.LabelImageDisk: "40"}
	maps.Copy(armLabels, release)
	arm := e.f.AddImage(hc.ArchitectureARM, armLabels)
	e.f.SetImageStatus(arm.ID, hc.ImageStatusCreating)

	st := e.report(t)
	if !strings.Contains(st["amd64"].Message, fmt.Sprintf("the server %d of the cluster \"c2\" is building it", other.ID)) {
		t.Errorf("amd64 waits for the other cluster: %+v", st["amd64"])
	}
	if !strings.Contains(st["arm64"].Message, fmt.Sprintf("the snapshot %d is creating", arm.ID)) {
		t.Errorf("arm64 waits for its snapshot: %+v", st["arm64"])
	}
	if n := len(e.up.uploads()); n != 0 {
		t.Errorf("nothing is built: %d", n)
	}
	s := e.buildServers(t)
	if len(s) != 1 || s[0].ID != other.ID {
		t.Errorf("only this cluster's leftover server is deleted: %v", s)
	}
	keys, _ := e.f.SSHKeys(context.Background(), hc.SSHKeyListOpts{ListOpts: hc.ListOpts{LabelSelector: hcloud.LabelImageBuild}})
	if len(keys) != 1 || keys[0].Name != "theirs" {
		t.Errorf("only this cluster's leftover key is deleted: %v", keys)
	}
}

func TestNoBuildWhenOffOrSelected(t *testing.T) {
	e := newBuildEnv(t, hcloud.WithBuildImages(false))
	if st := e.report(t)["amd64"]; st.Ready || st.Reason != vendors.CodeNoImage || !strings.Contains(st.Message, "no available Flatcar snapshot") {
		t.Errorf("building is off: %+v", st)
	}
	// A selector names the operator's images: never built.
	e = newBuildEnv(t)
	e.nc.Spec.Vendors.HCloud.Resources = &hcapi.Resources{Images: &common.Resource{Use: &common.ResourceUse{
		Tags: map[string]string{"team": "x"}}}}
	if st := e.report(t)["amd64"]; st.Ready || st.Reason == vendors.CodeImageBuilding || st.Reason == vendors.CodeNoImage {
		t.Errorf("a selector: %+v", st)
	}
	if n := len(e.up.uploads()); n != 0 {
		t.Errorf("nothing is built: %d", n)
	}
}

func TestFlatcarImageURL(t *testing.T) {
	got := hcloud.FlatcarImageURL("beta", "4801.1.0", "arm64").String()
	if got != "https://beta.release.flatcar-linux.net/arm64-usr/4801.1.0/flatcar_production_hetzner_image.bin.bz2" {
		t.Error(got)
	}
}

// TestBuildRunsOnTheTypeWithTheSmallestDisk: the snapshot takes the disk size of
// its build server, so the type comes from the live list, smallest disk first.
func TestBuildRunsOnTheTypeWithTheSmallestDisk(t *testing.T) {
	types := fake.DefaultServerTypes()
	for _, st := range types {
		if st.Name == "cpx22" {
			st.Disk = 20
		}
	}
	e := newBuildEnv(t, hcloud.WithAPI(fake.New(fake.WithServerTypes(types))))
	e.report(t)
	e.waitUploads(t, 1)
	if st := e.up.uploads()[0].ServerType; st == nil || st.Name != "cpx22" {
		t.Errorf("build type: %+v, want cpx22 (20 GB, the smallest)", st)
	}
}

// TestBiggerSnapshotIsRebuilt: a snapshot whose disk is bigger than the smallest
// type's counts as missing and is replaced by one built on that type, which
// carries its disk size as a label.
func TestBiggerSnapshotIsRebuilt(t *testing.T) {
	e := newBuildEnv(t)
	old := e.f.AddImage(hc.ArchitectureX86, map[string]string{"os": "flatcar", "flatcar-channel": "stable", "flatcar-version": "4800.0.0"})
	old.DiskSize = 80 // the smallest type of the default table has 40 GB
	e.report(t)
	e.waitUploads(t, 1)
	o := e.up.uploads()[0]
	if o.Architecture != hc.ArchitectureX86 || o.ServerType.Name != "cx23" || o.Labels[hcloud.LabelImageDisk] != "40" {
		t.Errorf("rebuild: %+v labels %v", o.ServerType, o.Labels)
	}
}

// buildLocations runs the builds of a class with the regions until both
// architectures are ready and returns the location of each upload.
func buildLocations(t *testing.T, e *buildEnv, regions ...string) map[hc.Architecture]string {
	t.Helper()
	e.nc.Spec.Vendors.HCloud.Regions = regions
	e.report(t)
	e.waitUploads(t, 1)
	e.up.release <- nil
	e.waitFor(t, "arm64 building", func(map[string]v1alpha1.ImageStatus) bool { return len(e.up.uploads()) == 2 })
	e.up.release <- nil
	e.waitFor(t, "both ready", func(st map[string]v1alpha1.ImageStatus) bool { return st["amd64"].Ready && st["arm64"].Ready })
	out := map[hc.Architecture]string{}
	for _, o := range e.up.uploads() {
		out[o.Architecture] = o.Location.Name
	}
	return out
}

// TestBuildLocationIsWhereTheArchitectureLaunches: the arm build skips the
// class's locations without an arm type, amd64 still builds in the first one,
// and every region's entry resolves to the one snapshot.
func TestBuildLocationIsWhereTheArchitectureLaunches(t *testing.T) {
	e := newBuildEnv(t)
	got := buildLocations(t, e, "ash", "hil", "nbg1", "hel1")
	if got[hc.ArchitectureX86] != "ash" || got[hc.ArchitectureARM] != "nbg1" {
		t.Errorf("build locations: %v, want amd64 ash, arm nbg1", got)
	}
	if n := len(e.up.uploads()); n != 2 {
		t.Errorf("one build per architecture: %d", n)
	}
	st, err := e.d.ReportImages(context.Background(), e.nc)
	if err != nil {
		t.Fatal(err)
	}
	refs := map[string]string{}
	for _, s := range st {
		if !s.Ready {
			t.Errorf("not ready: %+v", s)
		}
		if prev, ok := refs[s.Arch]; ok && prev != s.Ref {
			t.Errorf("%s resolves to %s and %s", s.Arch, prev, s.Ref)
		}
		refs[s.Arch] = s.Ref
	}
}

// TestBuildLocationPrefersTheClassRegions guards the order: the class's regions
// come before the project's other locations.
func TestBuildLocationPrefersTheClassRegions(t *testing.T) {
	e := newBuildEnv(t)
	got := buildLocations(t, e, "hel1", "fsn1")
	if got[hc.ArchitectureARM] != "hel1" {
		t.Errorf("arm build location %q, want the first region with arm (hel1)", got[hc.ArchitectureARM])
	}
}

// TestBuildLocationFallsBackToAnyLocation: no region of the class sells arm.
func TestBuildLocationFallsBackToAnyLocation(t *testing.T) {
	e := newBuildEnv(t)
	got := buildLocations(t, e, "ash", "hil")
	if got[hc.ArchitectureX86] != "ash" || got[hc.ArchitectureARM] != "fsn1" {
		t.Errorf("build locations: %v, want amd64 ash, arm fsn1", got)
	}
}

// TestNoArmAnywhereIsAClearError: no location can launch an arm type, so the
// build never starts.
func TestNoArmAnywhereIsAClearError(t *testing.T) {
	e := newBuildEnv(t)
	for _, loc := range []string{"fsn1", "nbg1", "hel1"} {
		e.f.SetDeprecation("cax11", loc, e.clk.Now().Add(-time.Hour), e.clk.Now().Add(-time.Minute))
	}
	e.nc.Spec.Vendors.HCloud.Regions = []string{"ash"}
	e.report(t)
	e.waitUploads(t, 1)
	e.up.release <- nil
	e.waitFor(t, "arm64 failed", func(st map[string]v1alpha1.ImageStatus) bool {
		return st["arm64"].Reason == vendors.CodeImageBuildFailed
	})
	if m := e.report(t)["arm64"].Message; !strings.Contains(m, "no arm server type is launchable in any location") {
		t.Errorf("message: %s", m)
	}
	if n := len(e.up.uploads()); n != 1 {
		t.Errorf("%d uploads, want only the amd64 one", n)
	}
	if s := e.buildServers(t); len(s) != 0 {
		t.Errorf("build servers: %v", s)
	}
}

// TestRetryAvoidsTheFailedLocation: after a failed build the next attempt runs
// in another launchable location, and in the same one when it is the only one.
func TestRetryAvoidsTheFailedLocation(t *testing.T) {
	e := newBuildEnv(t)
	e.nc.Spec.Vendors.HCloud.Regions = []string{"fsn1", "nbg1"}
	e.f.AddImage(hc.ArchitectureX86, map[string]string{"os": "flatcar", "flatcar-channel": "stable", "flatcar-version": "4800.0.0"})
	e.report(t)
	e.waitUploads(t, 1)
	e.up.release <- errors.New("boom")
	e.waitFor(t, "failed", func(st map[string]v1alpha1.ImageStatus) bool {
		return st["arm64"].Reason == vendors.CodeImageBuildFailed
	})
	e.clk.Step(16 * time.Minute)
	e.f.Tick()
	e.report(t)
	e.waitUploads(t, 2)
	ups := e.up.uploads()
	if ups[0].Location.Name != "fsn1" || ups[1].Location.Name != "nbg1" {
		t.Errorf("locations %s then %s, want fsn1 then nbg1", ups[0].Location.Name, ups[1].Location.Name)
	}
	// Only one location launches arm: the retry reuses it.
	e.up.release <- errors.New("boom")
	e.waitFor(t, "failed again", func(st map[string]v1alpha1.ImageStatus) bool {
		return st["arm64"].Reason == vendors.CodeImageBuildFailed
	})
	e.f.SetAvailable("cax11", "fsn1", false)
	e.f.SetAvailable("cax11", "hel1", false)
	e.clk.Step(16 * time.Minute)
	e.f.Tick()
	e.report(t)
	e.waitUploads(t, 3)
	if l := e.up.uploads()[2].Location.Name; l != "nbg1" {
		t.Errorf("retry location %s, want nbg1", l)
	}
	e.up.release <- nil
}

// TestClassesShareTheRunningArmBuild: a second class with other regions reports
// while the arm build runs; there is one upload and it sees the build started.
func TestClassesShareTheRunningArmBuild(t *testing.T) {
	e := newBuildEnv(t)
	e.f.AddImage(hc.ArchitectureX86, map[string]string{"os": "flatcar", "flatcar-channel": "stable", "flatcar-version": "4800.0.0"})
	e.nc.Spec.Vendors.HCloud.Regions = []string{"ash", "nbg1"}
	e.report(t)
	e.waitUploads(t, 1)
	b := e.nc.DeepCopy()
	b.Spec.Vendors.HCloud.Regions = []string{"hel1"}
	st, err := e.d.ReportImages(context.Background(), b)
	if err != nil {
		t.Fatal(err)
	}
	if len(st) != 2 || st[1].Arch != "arm64" || !strings.Contains(st[1].Message, "started") {
		t.Errorf("class B: %+v", st)
	}
	if n := len(e.up.uploads()); n != 1 {
		t.Errorf("%d uploads, want 1", n)
	}
	e.up.release <- nil
}

// TestOutOfStockArmIsStillBuiltInASupportedLocation: the API's available is a
// stock indicator, so when every location that sells the arm type reports it
// out of stock the build still starts in the first of them (a failure there
// rotates to the next one).
func TestOutOfStockArmIsStillBuiltInASupportedLocation(t *testing.T) {
	e := newBuildEnv(t)
	for _, loc := range []string{"fsn1", "nbg1", "hel1"} {
		e.f.SetAvailable("cax11", loc, false)
	}
	got := buildLocations(t, e, "ash")
	if got[hc.ArchitectureARM] != "fsn1" {
		t.Errorf("arm build location %q, want fsn1 (sold, out of stock)", got[hc.ArchitectureARM])
	}
}

// TestInStockLocationWinsOverOutOfStock: a location with the arm type in stock
// is preferred over an earlier one that only sells it.
func TestInStockLocationWinsOverOutOfStock(t *testing.T) {
	e := newBuildEnv(t)
	e.f.SetAvailable("cax11", "fsn1", false)
	got := buildLocations(t, e, "fsn1", "nbg1")
	if got[hc.ArchitectureARM] != "nbg1" {
		t.Errorf("arm build location %q, want nbg1", got[hc.ArchitectureARM])
	}
}

// TestFoundSnapshotIsNotReportedStuck: a snapshot that exists but that a cached
// lookup miss hid is reported as building once, then resolved by the next
// report, not described as building forever.
func TestFoundSnapshotIsNotReportedStuck(t *testing.T) {
	e := newBuildEnv(t)
	e.nc.Spec.Vendors.HCloud.Regions = []string{"fsn1"}
	req := vendors.ImageRequest{Region: "fsn1", Arch: "amd64", Channel: "stable", Version: "4800.0.0"}
	if _, err := e.d.ResolveImage(context.Background(), req); err == nil {
		t.Fatal("no snapshot yet")
	}
	e.f.AddImage(hc.ArchitectureX86, map[string]string{
		hcloud.LabelOS: "flatcar", hcloud.LabelFlatcarChannel: "stable", hcloud.LabelFlatcarVersion: "4800.0.0",
		hcloud.LabelImageDisk: "40",
	})
	first := e.report(t)["amd64"]
	if first.Ready || !strings.Contains(first.Message, "is available") {
		t.Fatalf("first report: %+v", first)
	}
	if second := e.report(t)["amd64"]; !second.Ready {
		t.Errorf("second report: %+v", second)
	}
}

// mixedDiskTypes: the EU sells cpx02 (20 GB) and cpx11 (40 GB), ash and hil
// only cpx11, and arm is cax11 in the EU.
func mixedDiskTypes() []*hc.ServerType {
	locs := fake.DefaultLocations()
	mk := func(id int64, name string, disk int, arch hc.Architecture, in ...string) *hc.ServerType {
		t := &hc.ServerType{
			ID: id, Name: name, Cores: 2, Memory: 4, Disk: disk, Architecture: arch, StorageType: hc.StorageTypeLocal,
		}
		for _, l := range locs {
			if slices.Contains(in, l.Name) {
				t.Locations = append(t.Locations, hc.ServerTypeLocation{Location: l, Available: true})
			}
		}
		return t
	}
	return []*hc.ServerType{
		mk(1, "cpx02", 20, hc.ArchitectureX86, "fsn1", "nbg1", "hel1"),
		mk(2, "cpx11", 40, hc.ArchitectureX86, "fsn1", "nbg1", "hel1", "ash", "hil"),
		mk(4, "cax11", 40, hc.ArchitectureARM, "fsn1", "nbg1", "hel1"),
	}
}

// reportAll is the image status of every region and architecture.
func (e *buildEnv) reportAll(t *testing.T) []v1alpha1.ImageStatus {
	t.Helper()
	st, err := e.d.ReportImages(context.Background(), e.nc)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func (e *buildEnv) allReady(t *testing.T) bool {
	t.Helper()
	st := e.reportAll(t)
	for _, s := range st {
		if !s.Ready {
			return false
		}
	}
	return len(st) == 4
}

// TestMixedSmallestDisksShareOneSnapshot: the smallest amd64 type has 20 GB in
// the EU and 40 GB in ash. The snapshot has the 20 GB of the smallest type sold
// anywhere, is built where that type is in stock (not in the class's first
// region ash), and every region reports it Ready, round after round.
func TestMixedSmallestDisksShareOneSnapshot(t *testing.T) {
	e := newBuildEnvWith(t, []fake.Option{fake.WithServerTypes(mixedDiskTypes())})
	e.nc.Spec.Vendors.HCloud.Regions = []string{"ash", "fsn1"}
	e.reportAll(t)
	e.waitUploads(t, 1)
	e.up.release <- nil
	e.waitFor(t, "arm64 building", func(map[string]v1alpha1.ImageStatus) bool { return len(e.up.uploads()) == 2 })
	e.up.release <- nil
	e.waitFor(t, "ready", func(map[string]v1alpha1.ImageStatus) bool { return e.allReady(t) })
	for _, o := range e.up.uploads() {
		if o.Location.Name != "fsn1" {
			t.Errorf("%s build in %s, want fsn1 (ash sells no 20 GB type)", o.Architecture, o.Location.Name)
		}
		if o.Architecture == hc.ArchitectureX86 && (o.ServerType.Name != "cpx02" || o.Labels[hcloud.LabelImageDisk] != "20") {
			t.Errorf("amd64 build type %s, disk label %s", o.ServerType.Name, o.Labels[hcloud.LabelImageDisk])
		}
	}
	for i := range 4 {
		if !e.allReady(t) {
			t.Fatalf("round %d: %+v", i, e.reportAll(t))
		}
		e.clk.Step(6 * time.Minute)
	}
	if n := len(e.up.uploads()); n != 2 {
		t.Errorf("%d uploads, want 2", n)
	}
}

// TestStockChangeBuildsNoSecondSnapshot: the snapshot size follows the types
// that are sold, not the stock, so the smallest type going out of stock and
// back neither rebuilds nor makes two snapshots.
func TestStockChangeBuildsNoSecondSnapshot(t *testing.T) {
	e := newBuildEnvWith(t, []fake.Option{fake.WithServerTypes(mixedDiskTypes())})
	e.nc.Spec.Vendors.HCloud.Regions = []string{"ash", "fsn1"}
	e.reportAll(t)
	e.waitUploads(t, 1)
	e.up.release <- nil
	e.waitFor(t, "arm64 building", func(map[string]v1alpha1.ImageStatus) bool { return len(e.up.uploads()) == 2 })
	e.up.release <- nil
	e.waitFor(t, "ready", func(map[string]v1alpha1.ImageStatus) bool { return e.allReady(t) })
	for _, stock := range []bool{false, true} {
		for _, loc := range []string{"fsn1", "nbg1", "hel1"} {
			e.f.SetAvailable("cpx02", loc, stock)
		}
		e.clk.Step(2 * time.Hour)
		e.f.Tick()
		if !e.allReady(t) {
			t.Fatalf("in stock %v: %+v", stock, e.reportAll(t))
		}
	}
	if n := len(e.up.uploads()); n != 2 {
		t.Errorf("%d uploads, want 2", n)
	}
	for _, s := range e.reportAll(t) {
		if s.Reason == hcloud.CodeImageAmbiguous {
			t.Errorf("ambiguous: %+v", s)
		}
	}
}

func flatcarLabels(disk string) map[string]string {
	return map[string]string{
		hcloud.LabelOS: "flatcar", hcloud.LabelFlatcarChannel: "stable", hcloud.LabelFlatcarVersion: "4800.0.0",
		hcloud.LabelImageDisk: disk,
	}
}

func (e *buildEnv) amd64Ref(t *testing.T, region string) string {
	t.Helper()
	img, err := e.d.ResolveImage(context.Background(), vendors.ImageRequest{
		Region: region, Arch: "amd64", Channel: "stable", Version: "4800.0.0",
	})
	if err != nil {
		t.Fatalf("%s: %v", region, err)
	}
	return img.Ref
}

// TestRetiredSmallestTypeKeepsOneSnapshot: a 40 GB leftover sits next to the
// 20 GB snapshot; when the 20 GB type is retired the size rises to 40 and the
// snapshot labelled 40 wins instead of an ImageAmbiguous in every region.
func TestRetiredSmallestTypeKeepsOneSnapshot(t *testing.T) {
	e := newBuildEnvWith(t, []fake.Option{fake.WithServerTypes(mixedDiskTypes())})
	e.nc.Spec.Vendors.HCloud.Regions = []string{"ash", "fsn1"}
	big := e.f.AddImage(hc.ArchitectureX86, flatcarLabels("40"))
	small := e.f.AddImage(hc.ArchitectureX86, flatcarLabels("20"))
	e.f.AddImage(hc.ArchitectureARM, flatcarLabels("40"))
	if got := e.amd64Ref(t, "fsn1"); got != fmt.Sprint(small.ID) {
		t.Fatalf("fsn1 uses %s, want the 20 GB snapshot %d", got, small.ID)
	}
	for _, loc := range []string{"fsn1", "nbg1", "hel1"} {
		e.f.SetDeprecation("cpx02", loc, e.clk.Now().Add(-time.Hour), e.clk.Now().Add(-time.Minute))
	}
	e.clk.Step(2 * time.Hour)
	if !e.allReady(t) {
		t.Fatalf("after the retirement: %+v", e.reportAll(t))
	}
	for _, r := range []string{"ash", "fsn1"} {
		if got := e.amd64Ref(t, r); got != fmt.Sprint(big.ID) {
			t.Errorf("%s uses %s, want the 40 GB snapshot %d", r, got, big.ID)
		}
	}
}

// TestBiggerSnapshotServesWhileTheRightOneBuilds: after an upgrade the old
// 40 GB snapshot keeps serving the regions whose smallest type has 40 GB while
// the 20 GB one is built for the EU, and the new one wins once it exists.
func TestBiggerSnapshotServesWhileTheRightOneBuilds(t *testing.T) {
	e := newBuildEnvWith(t, []fake.Option{fake.WithServerTypes(mixedDiskTypes())})
	e.nc.Spec.Vendors.HCloud.Regions = []string{"ash", "fsn1"}
	old := e.f.AddImage(hc.ArchitectureX86, flatcarLabels("40"))
	e.f.AddImage(hc.ArchitectureARM, flatcarLabels("40"))
	st := e.reportAll(t)
	e.waitUploads(t, 1)
	for _, s := range st {
		if s.Arch == "amd64" && s.Region == "ash" && !s.Ready {
			t.Errorf("ash amd64 not served by the old snapshot: %+v", s)
		}
	}
	if got := e.amd64Ref(t, "ash"); got != fmt.Sprint(old.ID) {
		t.Errorf("ash uses %s, want the old snapshot %d", got, old.ID)
	}
	e.up.release <- nil
	e.waitFor(t, "ready", func(map[string]v1alpha1.ImageStatus) bool { return e.allReady(t) })
	if got := e.amd64Ref(t, "ash"); got == fmt.Sprint(old.ID) {
		t.Errorf("ash still uses the 40 GB snapshot after the 20 GB one was built")
	}
}

// TestPickSnapshot: the choice among the snapshots of a release (newest first).
func TestPickSnapshot(t *testing.T) {
	img := func(id int64, disk float32, label string) *hc.Image {
		im := &hc.Image{ID: id, DiskSize: disk, Labels: map[string]string{}}
		if label != "" {
			im.Labels[hcloud.LabelImageDisk] = label
		}
		return im
	}
	for _, tc := range []struct {
		name        string
		imgs        []*hc.Image
		disk, local int
		want        int64 // 0: none
		ambiguous   bool
	}{
		{"unknown size, one", []*hc.Image{img(1, 40, "")}, 0, 0, 1, false},
		{"unknown size, none", nil, 0, 0, 0, false},
		{"unknown size, two", []*hc.Image{img(1, 40, ""), img(2, 20, "")}, 0, 0, 0, true},
		{"unlabelled snapshots that fit", []*hc.Image{img(1, 20, ""), img(2, 20, "")}, 40, 40, 0, true},
		{"two of the current size", []*hc.Image{img(1, 20, "20"), img(2, 20, "20")}, 20, 20, 0, true},
		{"the current size wins", []*hc.Image{img(1, 20, "20"), img(2, 40, "40")}, 40, 40, 2, false},
		{"only leftovers: the newest", []*hc.Image{img(1, 20, "20"), img(2, 30, "30")}, 40, 40, 1, false},
		{"too big, no stand-in", []*hc.Image{img(1, 40, "40")}, 20, 20, 0, false},
		{"stand-in: the smallest that fits the region", []*hc.Image{img(1, 80, "80"), img(2, 40, "40")}, 20, 80, 2, false},
		{"stand-in: the region's smallest type is smaller", []*hc.Image{img(1, 40, "40")}, 20, 20, 0, false},
	} {
		got, err := hcloud.PickSnapshot(tc.imgs, tc.disk, tc.local, "amd64", "stable", "4800.0.0")
		switch {
		case tc.ambiguous:
			if vendors.CodeOf(err) != hcloud.CodeImageAmbiguous || !strings.Contains(err.Error(), "stable 4800.0.0") {
				t.Errorf("%s: %v, want ImageAmbiguous", tc.name, err)
			}
		case err != nil:
			t.Errorf("%s: %v", tc.name, err)
		case tc.want == 0 && got != nil || tc.want != 0 && (got == nil || got.ID != tc.want):
			t.Errorf("%s: got %v, want %d", tc.name, got, tc.want)
		}
	}
}

// TestClassOnlyInAshKeepsTheBiggerSnapshot: every region of the class has a
// 40 GB smallest type, so the old 40 GB snapshot serves them and no build starts.
func TestClassOnlyInAshKeepsTheBiggerSnapshot(t *testing.T) {
	e := newBuildEnvWith(t, []fake.Option{fake.WithServerTypes(mixedDiskTypes())})
	e.nc.Spec.Vendors.HCloud.Regions = []string{"ash"}
	e.f.AddImage(hc.ArchitectureX86, flatcarLabels("40"))
	e.f.AddImage(hc.ArchitectureARM, flatcarLabels("40"))
	if !e.reportAllReady(t) {
		t.Fatalf("%+v", e.reportAll(t))
	}
	if n := len(e.up.uploads()); n != 0 {
		t.Errorf("%d uploads, want none", n)
	}
}

func (e *buildEnv) reportAllReady(t *testing.T) bool {
	t.Helper()
	st := e.reportAll(t)
	for _, s := range st {
		if !s.Ready {
			return false
		}
	}
	return len(st) == 2
}
