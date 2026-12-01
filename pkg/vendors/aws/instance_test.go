/*
This Source Code Form is subject to the terms of the Mozilla Public
License, v. 2.0. If a copy of the MPL was not distributed with this
file, You can obtain one at https://mozilla.org/MPL/2.0/.
*/

package aws_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"

	"github.com/SpareCores/scarpenter/internal/testutil"
	"github.com/SpareCores/scarpenter/pkg/apis/v1alpha1"
	awsapi "github.com/SpareCores/scarpenter/pkg/apis/v1alpha1/aws"
	"github.com/SpareCores/scarpenter/pkg/apis/v1alpha1/common"
	"github.com/SpareCores/scarpenter/pkg/bootstrap"
	"github.com/SpareCores/scarpenter/pkg/catalog"
	"github.com/SpareCores/scarpenter/pkg/catalog/model"
	"github.com/SpareCores/scarpenter/pkg/options"
	"github.com/SpareCores/scarpenter/pkg/vendors"
	"github.com/SpareCores/scarpenter/pkg/vendors/aws"
	"github.com/SpareCores/scarpenter/pkg/vendors/aws/fake"
	"github.com/SpareCores/scarpenter/pkg/vendors/facts"
)

// resolveSettings resolves the settings of a node like the CloudProvider does:
// defaults, the NodeClass's vendor block, the selected profiles.
func resolveSettings(t testing.TB, d *aws.Driver, block string, networking common.Networking, profiles vendors.Profiles, sel options.Selection,
) vendors.VendorSettings {
	t.Helper()
	if block == "" {
		block = "{}"
	}
	s, err := options.Resolve(d, options.Input{Block: json.RawMessage(block), Networking: networking, Profiles: profiles}, sel)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func runInput(t *testing.T, e *env) *ec2.RunInstancesInput {
	t.Helper()
	in := e.acct.Inputs("RunInstances")
	if len(in) == 0 {
		t.Fatal("no RunInstances call")
	}
	return in[len(in)-1].(*ec2.RunInstancesInput)
}

func golden(t *testing.T, name string, in *ec2.RunInstancesInput) {
	t.Helper()
	raw, err := json.MarshalIndent(in, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	testutil.Golden(t, name, append(raw, '\n'))
}

func subnetOf(e *env, region, zone string) string { return e.acct.DefaultSubnets(region)[zone] }

func TestRunInstancesInputGoldenDefaults(t *testing.T) {
	e := newEnv(t, envOptions{})
	req := request(testRegion, testZone, "m7i.large", vendors.CapacityOnDemand)
	req.Tags[vendors.TagNodeClaim] = "claim-1"
	req.IdempotencyKey = "11111111-2222-3333-4444-555555555555"
	req.Settings = resolveSettings(t, e.d, "", common.Networking{}, nil, options.Selection{})
	req.ExtraTags = map[string]string{"team": "data", "Name": "overridden-by-the-nodeclaim-name"}
	req.Prepared = &vendors.Prepared{Resources: []vendors.ResourceRef{
		{Kind: aws.KindSubnets, ID: subnetOf(e, testRegion, testZone)},
	}}
	if _, err := e.d.CreateInstance(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	in := runInput(t, e)
	in.NetworkInterfaces[0].SubnetId = new("subnet-redacted") // IDs of the fake depend on creation order
	golden(t, "runinstances_defaults.golden.json", in)
}

func TestRunInstancesInputGoldenEverything(t *testing.T) {
	r6 := fake.DefaultRegion(testRegion, "use1")
	r6.DefaultVPCIPv6 = true // publicIPv6 below needs a subnet with an IPv6 CIDR
	e := newEnv(t, envOptions{regions: []fake.RegionSpec{r6}})
	profiles := vendors.Profiles{
		vendors.ProfileStorage: {"db": json.RawMessage(`{"data":[
			{"name":"pgdata","volumeType":"gp3","volumeSize":"100Gi","iops":4000,"throughput":250,"mountPath":"/var/lib/pgdata","filesystem":"xfs"},
			{"name":"wal","volumeType":"io2","volumeSize":"50Gi","iops":5000,"encrypted":true,"kmsKeyID":"alias/my-key","mountPath":"/wal"}]}`)},
		vendors.ProfileNetwork:   {"fast": json.RawMessage(`{"enaExpress":{"enabled":true,"udp":true}}`)},
		vendors.ProfilePlacement: {"pinned": json.RawMessage(`{"placementGroup":{"strategy":"cluster"},"tenancy":"dedicated"}`)},
	}
	block := `{"storage":{"root":{"volumeType":"gp3","volumeSize":"128Gi","iops":6000,"throughput":500,"kmsKeyID":"arn:aws:kms:us-east-1:123456789012:key/example"}},` +
		`"instanceProfile":"my-node-profile","metadataOptions":{"httpPutResponseHopLimit":2}}`
	req := request(testRegion, "us-east-1b", "c7gn.large", vendors.CapacitySpot)
	req.Arch = "arm64"
	req.Tags[vendors.TagNodeClaim] = "claim-2"
	req.IdempotencyKey = "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
	req.Settings = resolveSettings(t, e.d, block, common.Networking{PublicIPv4: new(false), PublicIPv6: new(true)}, profiles,
		options.Selection{Storage: "db", Network: "fast", Placement: "pinned"})
	req.Prepared = &vendors.Prepared{Resources: []vendors.ResourceRef{
		{Kind: aws.KindSubnets, ID: subnetOf(e, testRegion, "us-east-1b")},
		{Kind: aws.KindSecurityGroups, ID: defaultSecurityGroup(t, e)},
	}}
	// A placement group the launch uses.
	pg := e.acct.EC2(testRegion)
	if _, err := pg.CreatePlacementGroup(context.Background(), &ec2.CreatePlacementGroupInput{
		GroupName: new("my-group"), Strategy: ec2types.PlacementStrategyCluster}); err != nil {
		t.Fatal(err)
	}
	req.Prepared.Resources = append(req.Prepared.Resources, vendors.ResourceRef{Kind: aws.KindPlacementGroups, Name: "my-group", ID: "pg-1"})
	// ipv6 and public ip off need a subnet; the default subnet has none, the
	// fake does not check it.
	if _, err := e.d.CreateInstance(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	in := runInput(t, e)
	in.NetworkInterfaces[0].SubnetId = new("subnet-redacted")
	in.NetworkInterfaces[0].Groups = []string{"sg-redacted"}
	golden(t, "runinstances_everything.golden.json", in)
}

func defaultSecurityGroup(t *testing.T, e *env) string {
	t.Helper()
	out, err := e.acct.EC2(testRegion).DescribeSecurityGroups(context.Background(), &ec2.DescribeSecurityGroupsInput{
		Filters: []ec2types.Filter{{Name: new("group-name"), Values: []string{"default"}}, {Name: new("vpc-id"), Values: []string{defaultVPC(&testing.T{}, e, testRegion)}}},
	})
	if err != nil || len(out.SecurityGroups) == 0 {
		t.Fatalf("default group: %v", err)
	}
	return *out.SecurityGroups[0].GroupId
}

func TestIMDSv2WithHopLimitOneByDefault(t *testing.T) {
	e := newEnv(t, envOptions{})
	req := request(testRegion, testZone, "m7i.large", vendors.CapacityOnDemand)
	req.Settings = e.d.Defaults()
	if _, err := e.d.CreateInstance(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	m := runInput(t, e).MetadataOptions
	if m.HttpTokens != ec2types.HttpTokensStateRequired || deref(m.HttpPutResponseHopLimit) != 1 ||
		m.HttpEndpoint != ec2types.InstanceMetadataEndpointStateEnabled || m.InstanceMetadataTags != ec2types.InstanceMetadataTagsStateDisabled {
		t.Errorf("metadata options = %+v, want IMDSv2 required, hop limit 1, tags in metadata off (overview section 8.6)", m)
	}
	// Even a launch with no settings at all gets it.
	req2 := request(testRegion, testZone, "m7i.large", vendors.CapacityOnDemand)
	if _, err := e.d.CreateInstance(context.Background(), req2); err != nil {
		t.Fatal(err)
	}
	if m := runInput(t, e).MetadataOptions; m.HttpTokens != ec2types.HttpTokensStateRequired || deref(m.HttpPutResponseHopLimit) != 1 {
		t.Errorf("without settings: %+v", m)
	}
}

func TestIdempotentCreateReturnsTheOriginal(t *testing.T) {
	e := newEnv(t, envOptions{})
	ctx := context.Background()
	req := request(testRegion, testZone, "m7i.large", vendors.CapacityOnDemand)
	first, err := e.d.CreateInstance(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if got := deref(runInput(t, e).ClientToken); len(got) != 64 || got == req.IdempotencyKey {
		t.Errorf("ClientToken %q, want 64 hex characters derived from the key", got)
	}
	again, err := e.d.CreateInstance(ctx, req)
	if err != nil || again.Ref != first.Ref {
		t.Fatalf("a replay returned %v, %v; want %s", again, err, first.Ref)
	}
	if n := len(e.acct.InstanceStates(testRegion)); n != 1 {
		t.Errorf("%d instances, want 1", n)
	}
}

// The ClientToken is the same for a retry of the identical request and differs
// as soon as the zone, type, capacity type, image, IPv6 setting or the
// NodeClaim differ: EC2 refuses a token met with other parameters.
func TestClientTokenIsUniquePerRequestAndStableForARetry(t *testing.T) {
	base := request(testRegion, testZone, "m7i.large", vendors.CapacityOnDemand)
	// token launches the request in a fresh account and returns the token sent.
	token := func(req vendors.CreateRequest) string {
		t.Helper()
		r := fake.DefaultRegion(testRegion, "use1")
		r.DefaultVPCIPv6 = true
		e := newEnv(t, envOptions{regions: []fake.RegionSpec{r}})
		if _, err := e.d.CreateInstance(context.Background(), req); err != nil {
			t.Fatal(err)
		}
		return deref(runInput(t, e).ClientToken)
	}
	want := token(base)
	if got := token(base); got != want {
		t.Errorf("the identical request got another token: %q, %q", want, got)
	}
	for name, mutate := range map[string]func(*vendors.CreateRequest){
		"zone":          func(r *vendors.CreateRequest) { r.Zone = "us-east-1b" },
		"type":          func(r *vendors.CreateRequest) { r.InstanceType = "m7i.xlarge" },
		"capacity type": func(r *vendors.CreateRequest) { r.CapacityType = vendors.CapacitySpot },
		"image":         func(r *vendors.CreateRequest) { r.Image.Ref = "ami-0000000000other" },
		"nodeclaim":     func(r *vendors.CreateRequest) { r.IdempotencyKey += "-2" },
		"ipv6": func(r *vendors.CreateRequest) {
			r.Settings = resolveSettings(t, newEnv(t, envOptions{}).d, "", common.Networking{PublicIPv6: new(true)}, nil,
				options.Selection{})
		},
	} {
		other := base
		mutate(&other)
		if got := token(other); got == want {
			t.Errorf("a request with another %s got the same token %q", name, got)
		}
	}
	// The user-data is not in the token (the rendering can change between two
	// Creates); the tags are.
	retry := base
	retry.UserData = []byte(`{"ignition":{"version":"3.4.0"},"again":true}`)
	if got := token(retry); got != want {
		t.Errorf("a retry with other user-data got another token")
	}
	retry = base
	retry.ExtraTags = map[string]string{"team": "other"}
	if got := token(retry); got == want {
		t.Errorf("a request with other tags got the same token")
	}
}

func TestClientTokenIsStableAcrossTheOrderOfTheSecurityGroups(t *testing.T) {
	e := newEnv(t, envOptions{})
	ctx := context.Background()
	sg2, err := e.acct.EC2(testRegion).CreateSecurityGroup(ctx, &ec2.CreateSecurityGroupInput{
		GroupName: new("second"), Description: new("second"), VpcId: new(defaultVPC(t, e, testRegion))})
	if err != nil {
		t.Fatal(err)
	}
	groups := []string{defaultSecurityGroup(t, e), *sg2.GroupId}
	req := request(testRegion, testZone, "m7i.large", vendors.CapacityOnDemand)
	e.acct.Fail(fake.Failure{Op: "RunInstances", Code: "InsufficientInstanceCapacity", Count: 2})
	for _, ids := range [][]string{groups, {groups[1], groups[0]}} {
		req.Prepared = &vendors.Prepared{}
		for _, id := range ids {
			req.Prepared.Resources = append(req.Prepared.Resources, vendors.ResourceRef{Kind: aws.KindSecurityGroups, ID: id})
		}
		if _, err := e.d.CreateInstance(ctx, req); !vendors.IsClass(err, vendors.InsufficientCapacity) {
			t.Fatalf("got %v", err)
		}
	}
	ins := e.acct.Inputs("RunInstances")
	if len(ins) != 2 {
		t.Fatalf("%d RunInstances calls, want 2", len(ins))
	}
	t1, t2 := ins[0].(*ec2.RunInstancesInput), ins[1].(*ec2.RunInstancesInput)
	if deref(t1.ClientToken) != deref(t2.ClientToken) || !slices.Equal(t1.NetworkInterfaces[0].Groups, t2.NetworkInterfaces[0].Groups) {
		t.Errorf("the order of the groups changed the request: %q %v, %q %v", deref(t1.ClientToken),
			t1.NetworkInterfaces[0].Groups, deref(t2.ClientToken), t2.NetworkInterfaces[0].Groups)
	}
}

func TestAnotherOfferingOfTheNodeClaimReturnsTheOriginalInstance(t *testing.T) {
	// An earlier attempt whose answer was lost may have created the instance in
	// another zone, type or capacity type: the lookup by the NodeClaim finds it,
	// so the retry does not launch a second one.
	for name, mutate := range map[string]func(*vendors.CreateRequest){
		"zone":          func(r *vendors.CreateRequest) { r.Zone = "us-east-1b" },
		"type":          func(r *vendors.CreateRequest) { r.InstanceType = "m7i.xlarge" },
		"capacity type": func(r *vendors.CreateRequest) { r.CapacityType = vendors.CapacitySpot },
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, envOptions{})
			ctx := context.Background()
			req := request(testRegion, testZone, "m7i.large", vendors.CapacityOnDemand)
			first, err := e.d.CreateInstance(ctx, req)
			if err != nil {
				t.Fatal(err)
			}
			replay := req
			mutate(&replay)
			got, err := e.d.CreateInstance(ctx, replay)
			if err != nil {
				t.Fatalf("the replay failed: %v", err)
			}
			if got.Ref != first.Ref || got.Zone != first.Zone || got.Type != first.Type || got.CapacityType != first.CapacityType {
				t.Errorf("the replay returned %+v, want the original %+v", got, first)
			}
			if n := len(e.acct.InstanceStates(testRegion)); n != 1 {
				t.Errorf("%d instances, want 1", n)
			}
			if n := e.acct.Calls("RunInstances"); n != 1 {
				t.Errorf("%d RunInstances calls, want 1", n)
			}
		})
	}
}

func TestATerminatedInstanceOfTheNodeClaimDoesNotCount(t *testing.T) {
	e := newEnv(t, envOptions{})
	ctx := context.Background()
	req := request(testRegion, testZone, "m7i.large", vendors.CapacityOnDemand)
	first, err := e.d.CreateInstance(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.d.DeleteInstance(ctx, first.Ref); err != nil {
		t.Fatal(err)
	}
	req.Zone = "us-east-1b"
	got, err := e.d.CreateInstance(ctx, req)
	if err != nil || got.Ref == first.Ref || got.Gone() {
		t.Errorf("after the first instance terminated: %+v, %v; want a new instance", got, err)
	}
}

func TestAFailedCreateLeavesTheKeyUnused(t *testing.T) {
	e := newEnv(t, envOptions{})
	ctx := context.Background()
	req := request(testRegion, testZone, "m7i.large", vendors.CapacityOnDemand)
	e.acct.Fail(fake.Failure{Op: "RunInstances", Code: "InsufficientInstanceCapacity"})
	if _, err := e.d.CreateInstance(ctx, req); !vendors.IsClass(err, vendors.InsufficientCapacity) {
		t.Fatalf("got %v, want InsufficientCapacity", err)
	}
	req.Zone = "us-east-1b"
	inst, err := e.d.CreateInstance(ctx, req)
	if err != nil || inst.Zone != "us-east-1b" {
		t.Errorf("the next attempt with the same key: %+v, %v", inst, err)
	}
}

func TestRetryWithOtherUserDataOrTagsReturnsTheInstance(t *testing.T) {
	e := newEnv(t, envOptions{})
	ctx := context.Background()
	req := request(testRegion, testZone, "m7i.large", vendors.CapacityOnDemand)
	first, err := e.d.CreateInstance(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	retry := req
	retry.UserData = []byte(`{"ignition":{"version":"3.4.0"},"again":true}`)
	retry.ExtraTags = map[string]string{"team": "other"}
	got, err := e.d.CreateInstance(ctx, retry)
	if err != nil || got.Ref != first.Ref {
		t.Errorf("the retry returned %v, %v; want %s", got, err, first.Ref)
	}
	if n := e.acct.Calls("RunInstances"); n != 1 {
		t.Errorf("%d RunInstances calls, want 1", n)
	}
}

// The tag lookup is the first answer; a mismatch looks again, because the tag
// index is eventually consistent. These two tests make the first lookup miss.
func TestMismatchWhoseInstanceExistsReturnsIt(t *testing.T) {
	e := newEnv(t, envOptions{})
	ctx := context.Background()
	req := request(testRegion, testZone, "m7i.large", vendors.CapacityOnDemand)
	first, err := e.d.CreateInstance(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	// The first lookup finds nothing (not yet indexed); the launch is a mismatch
	// (other user-data under the same token); the second lookup finds the instance.
	e.acct.Fail(fake.Failure{Op: "DescribeInstances", Code: "InvalidInstanceID.NotFound"})
	retry := req
	retry.UserData = []byte(`{"ignition":{"version":"3.4.0"},"again":true}`)
	got, err := e.d.CreateInstance(ctx, retry)
	if err != nil || got.Ref != first.Ref {
		t.Errorf("a mismatch with the instance existing: %v, %v; want %s", got, err, first.Ref)
	}
	if n := len(e.acct.InstanceStates(testRegion)); n != 1 {
		t.Errorf("%d instances, want 1", n)
	}
}

func TestMismatchWithoutAnInstanceRetriesWithASaltedToken(t *testing.T) {
	e := newEnv(t, envOptions{})
	ctx := context.Background()
	req := request(testRegion, testZone, "m7i.large", vendors.CapacityOnDemand)
	e.acct.Fail(fake.Failure{Op: "RunInstances", Code: "InsufficientInstanceCapacity"})
	if _, err := e.d.CreateInstance(ctx, req); !vendors.IsClass(err, vendors.InsufficientCapacity) {
		t.Fatalf("got %v, want InsufficientCapacity", err)
	}
	failedToken := deref(runInput(t, e).ClientToken)
	// The same request with other user-data: the token is the same, EC2 keeps it
	// for the failed call and answers a mismatch; nothing exists, so the driver
	// repeats the call with a salted token.
	retry := req
	retry.UserData = []byte(`{"ignition":{"version":"3.4.0"},"again":true}`)
	inst, err := e.d.CreateInstance(ctx, retry)
	if err != nil || inst == nil {
		t.Fatalf("the retry: %v, %v", inst, err)
	}
	ins := e.acct.Inputs("RunInstances")
	if len(ins) != 3 {
		t.Fatalf("%d RunInstances calls, want 3 (failed, mismatch, salted)", len(ins))
	}
	// The inputs are recorded by pointer, so the last one shows the salted token;
	// the second call was answered with the mismatch under the failed call's token.
	if salted := deref(ins[2].(*ec2.RunInstancesInput).ClientToken); salted == failedToken {
		t.Errorf("the retry kept the token %q", salted)
	}
}

func TestTwoMismatchesAreRetryableAndMarkNoOffering(t *testing.T) {
	e := newEnv(t, envOptions{})
	req := request(testRegion, testZone, "m7i.large", vendors.CapacityOnDemand)
	e.acct.Fail(fake.Failure{Op: "RunInstances", Code: "IdempotentParameterMismatch", Count: -1})
	_, err := e.d.CreateInstance(context.Background(), req)
	if !vendors.IsClass(err, vendors.Retryable) {
		t.Errorf("endless mismatches: %v, want Retryable (no offering is marked)", err)
	}
}

func TestTheNodeClaimLookupFiltersOnTheCluster(t *testing.T) {
	e := newEnv(t, envOptions{})
	ctx := context.Background()
	req := request(testRegion, testZone, "m7i.large", vendors.CapacityOnDemand)
	if _, err := e.d.CreateInstance(ctx, req); err != nil {
		t.Fatal(err)
	}
	// The lookup before the launch is the first DescribeInstances call.
	calls := e.acct.Inputs("DescribeInstances")
	if len(calls) == 0 {
		t.Fatal("no DescribeInstances call")
	}
	names := make([]string, 0, 4)
	for _, f := range calls[0].(*ec2.DescribeInstancesInput).Filters {
		names = append(names, deref(f.Name))
	}
	for _, k := range []vendors.TagKey{vendors.TagCluster, vendors.TagNodeClaim} {
		if want := "tag:" + e.d.TagKey(k); !slices.Contains(names, want) {
			t.Errorf("the lookup filters %v lack %s", names, want)
		}
	}
	// A NodeClaim of the same name in another cluster does not find it.
	other := req
	other.Tags = maps.Clone(req.Tags)
	other.Tags[vendors.TagCluster] = "another-cluster"
	got, err := e.d.CreateInstance(ctx, other)
	if err != nil || got.Tags[vendors.TagCluster] != "another-cluster" {
		t.Errorf("a launch of the same NodeClaim name in another cluster: %v, %v; want its own instance", got, err)
	}
}

func TestUserDataLimit(t *testing.T) {
	e := newEnv(t, envOptions{})
	ctx := context.Background()
	req := request(testRegion, testZone, "m7i.large", vendors.CapacityOnDemand)
	req.UserData = []byte(strings.Repeat("x", 16*1024))
	if _, err := e.d.CreateInstance(ctx, req); err != nil {
		t.Fatalf("user-data of exactly 16 KiB: %v", err)
	}
	calls := e.acct.Calls("RunInstances")
	req = request(testRegion, testZone, "m7i.large", vendors.CapacityOnDemand)
	req.UserData = []byte(strings.Repeat("x", 16*1024+1))
	err := func() error { _, err := e.d.CreateInstance(ctx, req); return err }()
	if vendors.ClassOf(err) != vendors.Fatal || !strings.Contains(err.Error(), "16384") {
		t.Errorf("one byte too much: %v, want Fatal naming the limit", err)
	}
	if e.acct.Calls("RunInstances") != calls {
		t.Error("an oversized user-data reached EC2")
	}
	// The user-data is sent base64-encoded.
	enc := deref(runInput(t, e).UserData)
	if raw, err := base64.StdEncoding.DecodeString(enc); err != nil || len(raw) != 16*1024 {
		t.Errorf("user-data on the wire: %d bytes, %v", len(raw), err)
	}
}

func TestRootVolumeSmallerThanTheImageIsFatal(t *testing.T) {
	e := newEnv(t, envOptions{})
	req := request(testRegion, testZone, "m7i.large", vendors.CapacityOnDemand)
	req.Image.RootDiskBytes = 100 << 30
	req.Settings = e.d.Defaults() // 64 GiB
	err := func() error { _, err := e.d.CreateInstance(context.Background(), req); return err }()
	if vendors.ClassOf(err) != vendors.Fatal || !strings.Contains(err.Error(), "100 GiB") {
		t.Errorf("got %v", err)
	}
}

func TestRootDeviceNameComesFromTheImage(t *testing.T) {
	e := newEnv(t, envOptions{})
	e.acct.AddImage(testRegion, fake.Image{ID: "ami-0000000000sda1", Name: "other", Owner: "x", RootDevice: "/dev/sda1"})
	req := request(testRegion, testZone, "m7i.large", vendors.CapacityOnDemand)
	req.Image.Ref = "ami-0000000000sda1"
	req.Settings = e.d.Defaults()
	if _, err := e.d.CreateInstance(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if got := deref(runInput(t, e).BlockDeviceMappings[0].DeviceName); got != "/dev/sda1" {
		t.Errorf("root device %q, want the image's /dev/sda1", got)
	}
	// An image DescribeImages does not know falls back to Flatcar's.
	req = request(testRegion, testZone, "m7i.large", vendors.CapacityOnDemand)
	req.Settings = e.d.Defaults()
	if _, err := e.d.CreateInstance(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if got := deref(runInput(t, e).BlockDeviceMappings[0].DeviceName); got != "/dev/xvda" {
		t.Errorf("root device %q, want /dev/xvda", got)
	}
}

func TestLaunchWithoutPreparedResourcesUsesTheDefaultSubnet(t *testing.T) {
	e := newEnv(t, envOptions{})
	req := request(testRegion, "us-east-1c", "m7i.large", vendors.CapacityOnDemand)
	if _, err := e.d.CreateInstance(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if got, want := deref(runInput(t, e).NetworkInterfaces[0].SubnetId), subnetOf(e, testRegion, "us-east-1c"); got != want {
		t.Errorf("subnet %q, want the default subnet of the zone %q", got, want)
	}
	// A zone the account has no subnet in is unusable.
	req = request(testRegion, "us-east-1z", "m7i.large", vendors.CapacityOnDemand)
	if _, err := e.d.CreateInstance(context.Background(), req); !vendors.IsClass(err, vendors.ZoneUnusable) {
		t.Errorf("a zone without a subnet: %v, want ZoneUnusable", err)
	}
}

func TestInstanceStatesAndAddresses(t *testing.T) {
	e := newEnv(t, envOptions{})
	ctx := context.Background()
	inst, err := e.d.CreateInstance(ctx, request(testRegion, testZone, "m7i.large", vendors.CapacityOnDemand))
	if err != nil {
		t.Fatal(err)
	}
	if inst.State != vendors.StateRunning || inst.Zone != testZone || inst.Type != "m7i.large" || inst.Region != testRegion {
		t.Errorf("instance %+v", inst)
	}
	if len(inst.Addresses) != 2 || !strings.HasPrefix(inst.Addresses[0], "10.") || !strings.HasPrefix(inst.Addresses[1], "203.") {
		t.Errorf("addresses %v, want the private and the public IPv4", inst.Addresses)
	}
	if inst.PublicIPv4 != inst.Addresses[1] || inst.PublicIPv6 != "" {
		t.Errorf("public addresses %q %q, want the public IPv4 only", inst.PublicIPv4, inst.PublicIPv6)
	}
	id := inst.Ref.ID()
	for state, want := range map[ec2types.InstanceStateName]string{
		ec2types.InstanceStateNamePending:      vendors.StatePending,
		ec2types.InstanceStateNameStopping:     vendors.StateTerminating,
		ec2types.InstanceStateNameStopped:      vendors.StateTerminating,
		ec2types.InstanceStateNameShuttingDown: vendors.StateTerminating,
		ec2types.InstanceStateNameTerminated:   vendors.StateTerminated,
	} {
		e.acct.SetInstanceState(testRegion, id, state)
		got, err := e.d.GetInstance(ctx, inst.Ref)
		if err != nil || got.State != want {
			t.Errorf("EC2 state %s: %+v, %v; want %s", state, got, err, want)
		}
	}
	spot, _ := e.d.CreateInstance(ctx, request(testRegion, testZone, "m7i.large", vendors.CapacitySpot))
	if spot.CapacityType != vendors.CapacitySpot {
		t.Errorf("a spot instance is %q", spot.CapacityType)
	}
}

func TestTagsRoundTripThroughTheTagKeyMapping(t *testing.T) {
	e := newEnv(t, envOptions{})
	for _, k := range vendors.TagKeys {
		if got, want := e.d.TagKey(k), "scarpenter.sparecores.com/"+string(k); got != want {
			t.Errorf("TagKey(%s) = %q, want %q", k, got, want)
		}
	}
	req := request(testRegion, testZone, "m7i.large", vendors.CapacityOnDemand)
	req.ExtraTags = map[string]string{"team": "data", "scarpenter.sparecores.com/cluster": "forged"}
	inst, err := e.d.CreateInstance(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if inst.Tags[vendors.TagCluster] != testCluster {
		t.Errorf("a NodeClass tag overrode the cluster tag: %v", inst.Tags)
	}
	tags := map[string]string{}
	for _, ts := range runInput(t, e).TagSpecifications {
		got := map[string]string{}
		for _, tg := range ts.Tags {
			got[*tg.Key] = *tg.Value
		}
		if tags[string(ts.ResourceType)] != "" {
			t.Fatal("duplicate resource type")
		}
		tags[string(ts.ResourceType)] = "x"
		if got["Name"] != req.Tags[vendors.TagNodeClaim] || got["team"] != "data" {
			t.Errorf("%s tags %v: want Name=<nodeclaim> and the NodeClass's tags", ts.ResourceType, got)
		}
	}
	for _, rt := range []string{"instance", "volume", "network-interface"} {
		if tags[rt] == "" {
			t.Errorf("no tag specification for %s", rt)
		}
	}
}

func TestFindListAndDelete(t *testing.T) {
	e := newEnv(t, envOptions{})
	ctx := context.Background()
	refs := make([]vendors.InstanceRef, 0, 7)
	for range 7 { // more than a page
		inst, err := e.d.CreateInstance(ctx, request(testRegion, testZone, "m7i.large", vendors.CapacityOnDemand))
		if err != nil {
			t.Fatal(err)
		}
		refs = append(refs, inst.Ref)
	}
	other := request("eu-central-1", "eu-central-1a", "m7i.large", vendors.CapacityOnDemand)
	other.Tags[vendors.TagCluster] = "another-cluster"
	if _, err := e.d.CreateInstance(ctx, other); err != nil {
		t.Fatal(err)
	}
	cluster := map[vendors.TagKey]string{vendors.TagCluster: testCluster}
	list, err := e.d.ListInstances(ctx, []string{testRegion, "eu-central-1", "nowhere-1"}, cluster)
	if err != nil || len(list) != 7 {
		t.Fatalf("listed %d instances, %v; want the 7 of this cluster (another cluster's and unknown regions excluded)", len(list), err)
	}
	if err := e.d.DeleteInstance(ctx, refs[0]); err != nil {
		t.Fatal(err)
	}
	e.acct.SetInstanceState(testRegion, refs[1].ID(), ec2types.InstanceStateNameShuttingDown)
	list, _ = e.d.ListInstances(ctx, []string{testRegion}, cluster)
	// Only the terminated one is dropped: a shutting-down instance is listed
	// terminating, so that the garbage collector can delete it again.
	if len(list) != 6 {
		t.Errorf("listed %d, want 6 (terminated ones are not listed)", len(list))
	}
	var running *vendors.Instance
	for _, i := range list {
		switch {
		case i.Ref == refs[1] && i.State != vendors.StateTerminating:
			t.Errorf("the shutting-down instance is listed %q, want terminating", i.State)
		case i.Ref != refs[1] && running == nil:
			running = i
		}
	}
	// Find picks the newest of the instances that are not terminated or shutting down.
	byClaim := map[vendors.TagKey]string{vendors.TagNodeClaim: running.Tags[vendors.TagNodeClaim]}
	found, err := e.d.FindInstance(ctx, testRegion, byClaim)
	if err != nil || found.Ref != running.Ref {
		t.Errorf("FindInstance = %v, %v", found, err)
	}
	e.acct.SetInstanceState(testRegion, refs[2].ID(), ec2types.InstanceStateNameStopped)
	stopped, err := e.d.FindInstance(ctx, testRegion, map[vendors.TagKey]string{
		vendors.TagNodeClaim: tagOf(t, e, refs[2], vendors.TagNodeClaim)})
	if err != nil || stopped.Ref != refs[2] || stopped.State != vendors.StateTerminating {
		t.Errorf("FindInstance of a stopped instance = %v, %v; want it, terminating", stopped, err)
	}
	if err := e.d.DeleteInstance(ctx, refs[2]); err != nil {
		t.Fatal(err)
	}
	if got := e.acct.InstanceStates(testRegion)[refs[2].ID()]; got != ec2types.InstanceStateNameTerminated {
		t.Errorf("DeleteInstance of a stopped instance left it %s", got)
	}
	if _, err := e.d.FindInstance(ctx, "nowhere-1", byClaim); !vendors.IsClass(err, vendors.NotFound) {
		t.Errorf("FindInstance in an unknown region: %v", err)
	}
	for _, ref := range []vendors.InstanceRef{refs[0], "us-east-1/i-00000000000000000", "us-east-1/not-an-instance", "us-east-1/"} {
		if err := e.d.DeleteInstance(ctx, ref); err != nil {
			t.Errorf("DeleteInstance(%s) = %v; a gone instance is success", ref, err)
		}
	}
	if _, err := e.d.GetInstance(ctx, "us-east-1/not-an-instance"); !vendors.IsClass(err, vendors.NotFound) {
		t.Errorf("GetInstance of a malformed ID: %v", err)
	}
	if _, err := e.d.GetInstance(ctx, "us-east-1/"); !vendors.IsClass(err, vendors.NotFound) {
		t.Errorf("GetInstance without an ID: %v", err)
	}
	// A region part the account cannot use (empty or unknown) is a reference to
	// nothing, not a Fatal error.
	for _, ref := range []vendors.InstanceRef{"/i-00000000000000000", "no-such-region/i-00000000000000000", "i-00000000000000000"} {
		if _, err := e.d.GetInstance(ctx, ref); !vendors.IsClass(err, vendors.NotFound) {
			t.Errorf("GetInstance(%q) = %v, want NotFound", ref, err)
		}
		if err := e.d.DeleteInstance(ctx, ref); err != nil {
			t.Errorf("DeleteInstance(%q) = %v, want success", ref, err)
		}
	}
}

func TestDeleteErrorsAreClassified(t *testing.T) {
	e := newEnv(t, envOptions{})
	inst, err := e.d.CreateInstance(context.Background(), request(testRegion, testZone, "m7i.large", vendors.CapacityOnDemand))
	if err != nil {
		t.Fatal(err)
	}
	e.acct.Fail(fake.Failure{Op: "TerminateInstances", Code: "RequestLimitExceeded"})
	if err := e.d.DeleteInstance(context.Background(), inst.Ref); !vendors.IsClass(err, vendors.Retryable) {
		t.Errorf("throttled delete: %v", err)
	}
}

func TestPerCallTimeouts(t *testing.T) {
	// A call that hangs ends with a Retryable error when its deadline passes
	// (plan 04 review N4): for the API calls and for RunInstances.
	for _, op := range []string{"DescribeInstances", "RunInstances", "DescribeAvailabilityZones", "GetServiceQuota"} {
		t.Run(op, func(t *testing.T) {
			e := newEnv(t, envOptions{timeout: 30 * time.Millisecond})
			e.acct.Fail(fake.Failure{Op: op, Block: true, Count: -1})
			ctx := context.Background()
			var err error
			switch op {
			case "DescribeInstances":
				_, err = e.d.GetInstance(ctx, "us-east-1/i-00000000000000001")
			case "RunInstances":
				_, err = e.d.CreateInstance(ctx, request(testRegion, testZone, "m7i.large", vendors.CapacityOnDemand))
			case "DescribeAvailabilityZones":
				_, err = e.d.Zones(ctx, testRegion)
			default:
				_, err = e.d.Quotas(ctx, testRegion)
			}
			if !vendors.IsClass(err, vendors.Retryable) || vendors.CodeOf(err) != "CallTimeout" {
				t.Errorf("a hung %s: %v, want Retryable CallTimeout", op, err)
			}
		})
	}
}

func TestACanceledCallerContextIsRetryable(t *testing.T) {
	e := newEnv(t, envOptions{})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := e.d.GetInstance(ctx, "us-east-1/i-00000000000000001"); !vendors.IsClass(err, vendors.Retryable) {
		t.Errorf("got %v", err)
	}
}

func TestTwoRegionsKeepTheirOwnInstances(t *testing.T) {
	e := newEnv(t, envOptions{})
	ctx := context.Background()
	a, _ := e.d.CreateInstance(ctx, request(testRegion, testZone, "m7i.large", vendors.CapacityOnDemand))
	b, _ := e.d.CreateInstance(ctx, request("eu-central-1", "eu-central-1b", "m7i.large", vendors.CapacityOnDemand))
	if a.Ref.Region() != testRegion || b.Ref.Region() != "eu-central-1" || b.Zone != "eu-central-1b" {
		t.Errorf("%+v %+v", a, b)
	}
	if _, err := e.d.GetInstance(ctx, vendors.NewInstanceRef(testRegion, b.Ref.ID())); !vendors.IsClass(err, vendors.NotFound) {
		t.Errorf("an instance asked for in the wrong region: %v", err)
	}
	_ = slices.Contains[[]string]
}

func TestUserDataLimitIsTheBootstrapBudget(t *testing.T) {
	// The renderer holds the user-data to its budget (default templates are about
	// 5 KiB, with a cluster CA of the size of an RSA-2048 CA); EC2 refuses more
	// than 16 KiB raw. The two must be the same number, or a rendering that fits
	// the budget could still be refused by EC2, or the driver would refuse
	// what the budget allows. The real size with an EKS CA bundle is measured in
	// plan 10 (L5).
	if aws.MaxUserData != bootstrap.MaxUserDataSize {
		t.Errorf("the driver's user-data limit is %d, the bootstrap budget %d", aws.MaxUserData, bootstrap.MaxUserDataSize)
	}
}

func TestOnlySpotLaunchesTagTheSpotRequest(t *testing.T) {
	// The documented IAM policy allows RunInstances on spot-instances-request only
	// with the cluster request tag; EC2 refuses such tags on an on-demand launch.
	e := newEnv(t, envOptions{})
	for capacity, want := range map[string]bool{vendors.CapacitySpot: true, vendors.CapacityOnDemand: false} {
		if _, err := e.d.CreateInstance(context.Background(), request(testRegion, testZone, "m7i.large", capacity)); err != nil {
			t.Fatalf("%s: %v", capacity, err)
		}
		var tagged bool
		for _, ts := range runInput(t, e).TagSpecifications {
			if ts.ResourceType == ec2types.ResourceTypeSpotInstancesRequest {
				tagged = len(ts.Tags) > 0 && deref(ts.Tags[0].Key) != ""
				found := false
				for _, tg := range ts.Tags {
					found = found || deref(tg.Key) == "scarpenter.sparecores.com/cluster"
				}
				if !found {
					t.Errorf("the spot request lacks the cluster tag: %v", ts.Tags)
				}
			}
		}
		if tagged != want {
			t.Errorf("%s: spot request tagged = %v, want %v", capacity, tagged, want)
		}
	}
}

func TestDeleteInstanceRefusesAnInstanceThatIsNotOurs(t *testing.T) {
	e := newEnv(t, envOptions{})
	ctx := context.Background()
	foreign := e.acct.AddForeignInstance(testRegion, "m7i.large", false, ec2types.InstanceStateNameRunning)
	ref := vendors.NewInstanceRef(testRegion, foreign)
	err := e.d.DeleteInstance(ctx, ref)
	if vendors.ClassOf(err) != vendors.Fatal || !strings.Contains(err.Error(), foreign) {
		t.Errorf("deleting a foreign instance: %v, want Fatal naming it", err)
	}
	if e.acct.InstanceStates(testRegion)[foreign] != ec2types.InstanceStateNameRunning {
		t.Error("a foreign instance was terminated")
	}
	if e.acct.Calls("TerminateInstances") != 0 {
		t.Error("TerminateInstances was called for a foreign instance")
	}
	// An instance of another cluster is foreign too.
	req := request(testRegion, testZone, "m7i.large", vendors.CapacityOnDemand)
	req.Tags[vendors.TagCluster] = "another-cluster"
	other, err := e.d.CreateInstance(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.d.DeleteInstance(ctx, other.Ref); vendors.ClassOf(err) != vendors.Fatal {
		t.Errorf("another cluster's instance: %v", err)
	}
	// A foreign instance that is already gone is not a problem.
	e.acct.SetInstanceState(testRegion, foreign, ec2types.InstanceStateNameTerminated)
	if err := e.d.DeleteInstance(ctx, ref); err != nil {
		t.Errorf("a terminated foreign instance: %v", err)
	}
}

// emptyDescribe answers every DescribeInstances with nothing and no error.
type emptyDescribe struct{ aws.EC2API }

func (emptyDescribe) DescribeInstances(context.Context, *ec2.DescribeInstancesInput, ...func(*ec2.Options)) (*ec2.DescribeInstancesOutput, error) {
	return &ec2.DescribeInstancesOutput{}, nil
}

func TestDeleteInstanceTerminatesNothingItCouldNotCheck(t *testing.T) {
	acct := fake.New()
	d := aws.New(aws.WithClientFactory(func(_ context.Context, region string) (aws.Clients, error) {
		return aws.Clients{EC2: emptyDescribe{acct.EC2(region)}, Quotas: acct.Quotas(region)}, nil
	}))
	if err := d.Init(context.Background(), vendors.Config{ClusterName: testCluster}); err != nil {
		t.Fatal(err)
	}
	if err := d.DeleteInstance(context.Background(), "us-east-1/i-00000000000000001"); err != nil {
		t.Errorf("got %v", err)
	}
	if n := acct.Calls("TerminateInstances"); n != 0 {
		t.Errorf("%d terminations of an instance whose ownership was not seen", n)
	}
}

func TestPublicIPv6NeedsASubnetWithIPv6(t *testing.T) {
	ctx := context.Background()
	for name, tc := range map[string]struct {
		ipv6    bool
		wantErr bool
	}{"default VPC with IPv6": {true, false}, "default VPC without IPv6": {false, true}} {
		t.Run(name, func(t *testing.T) {
			r := fake.DefaultRegion(testRegion, "use1")
			r.DefaultVPCIPv6 = tc.ipv6
			e := newEnv(t, envOptions{regions: []fake.RegionSpec{r}})
			req := request(testRegion, testZone, testType, vendors.CapacityOnDemand)
			req.Settings = resolveSettings(t, e.d, "", common.Networking{PublicIPv6: new(true)}, nil, options.Selection{})
			inst, err := e.d.CreateInstance(ctx, req)
			if (err != nil) != tc.wantErr {
				t.Fatalf("got %v", err)
			}
			if err == nil {
				v6 := false
				for _, a := range inst.Addresses {
					v6 = v6 || strings.Contains(a, ":")
				}
				if !v6 {
					t.Errorf("addresses %v: no IPv6", inst.Addresses)
				}
			}
		})
	}
}

// noIPv6Types has m3.medium, which EC2 reports without IPv6 support.
var noIPv6Types = []fake.InstanceType{{Name: "m7i.large", VCPUs: 2}, {Name: "m3.medium", VCPUs: 1, NoIPv6: true}}

func ipv6Env(t *testing.T) *env {
	t.Helper()
	r := fake.DefaultRegion(testRegion, "use1")
	r.DefaultVPCIPv6 = true
	return newEnv(t, envOptions{types: noIPv6Types, regions: []fake.RegionSpec{r}})
}

func TestIPv6OnATypeWithoutIPv6IsNotOffered(t *testing.T) {
	ctx := context.Background()
	e := ipv6Env(t)
	warmTypes(t, e)
	withIPv6 := resolveSettings(t, e.d, "", common.Networking{PublicIPv6: new(true)}, nil, options.Selection{})
	withoutIPv6 := resolveSettings(t, e.d, "", common.Networking{PublicIPv6: new(false)}, nil, options.Selection{})
	m3 := vendors.CatalogType{APIReference: "m3.medium"}
	if why := e.d.RefuseSettings(withIPv6, m3); !strings.Contains(why, "m3.medium") {
		t.Errorf("the catalog reason for publicIPv6 on m3.medium is %q, want one that names the type", why)
	}
	if why := e.d.RefuseSettings(withoutIPv6, m3); why != "" {
		t.Errorf("without publicIPv6 the type is refused: %q", why)
	}
	if why := e.d.RefuseSettings(withIPv6, vendors.CatalogType{APIReference: "m7i.large"}); why != "" {
		t.Errorf("a type with IPv6 is refused: %q", why)
	}
	if why := e.d.RefuseSettings(withIPv6, vendors.CatalogType{APIReference: "unknown.type"}); why != "" {
		t.Errorf("a type without facts is refused: %q", why)
	}

	// The launch backstop: no call, and the rejection is the NodeClass's alone.
	req := request(testRegion, testZone, "m3.medium", vendors.CapacitySpot)
	req.Settings = withIPv6
	_, err := e.d.CreateInstance(ctx, req)
	if !vendors.IsClass(err, vendors.InvalidOffering) || !vendors.IsClassScoped(err) {
		t.Errorf("IPv6 on m3.medium: %v, want a class-scoped InvalidOffering", err)
	}
	if n := e.acct.Calls("RunInstances"); n != 0 {
		t.Errorf("%d RunInstances calls, want none", n)
	}

	// Without publicIPv6 the type launches.
	req.Settings = withoutIPv6
	if _, err := e.d.CreateInstance(ctx, req); err != nil {
		t.Errorf("m3.medium without publicIPv6: %v", err)
	}
}

// The driver, the facts and the catalog's class together: m3.medium is refused
// for a NodeClass with publicIPv6 (the catalog drops it as NotLaunchable with
// this reason, see the catalog tests), and not for one without.
func TestFactsRefuseTheTypeWithoutIPv6OnlyForAnIPv6Class(t *testing.T) {
	e := ipv6Env(t)
	warmTypes(t, e)
	f := facts.New(facts.Options{Registry: vendors.NewRegistryFrom(e.d)})
	if err := f.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	class := func(ipv6 bool) *catalog.Class {
		c, err := catalog.ClassFromNodeClass(&v1alpha1.SCNodeClass{Spec: v1alpha1.SCNodeClassSpec{
			Vendors:    v1alpha1.VendorBlocks{AWS: &awsapi.Settings{}},
			Networking: common.Networking{PublicIPv6: new(ipv6)}}})
		if err != nil {
			t.Fatal(err)
		}
		return &c
	}
	server := func(name string) *model.Server { return &model.Server{Vendor: "aws", APIReference: name} }
	if why := f.SettingsRefusal("aws", class(true), server("m3.medium")); !strings.Contains(why, "m3.medium") {
		t.Errorf("publicIPv6 class, m3.medium: %q, want a reason", why)
	}
	if why := f.SettingsRefusal("aws", class(false), server("m3.medium")); why != "" {
		t.Errorf("class without IPv6, m3.medium: %q", why)
	}
	if why := f.SettingsRefusal("aws", class(true), server("m7i.large")); why != "" {
		t.Errorf("publicIPv6 class, m7i.large: %q", why)
	}
}

func TestEC2RefusalOfIPv6TeachesTheTypeTable(t *testing.T) {
	// The type facts say IPv6 is fine (here m7i.large; EC2 is made to refuse): the
	// error is the NodeClass's alone, and the type table learns it, so that the
	// catalog drops the type for the NodeClasses that ask for IPv6 at its next
	// rebuild (the epoch of the node options moves).
	e := ipv6Env(t)
	warmTypes(t, e)
	s := resolveSettings(t, e.d, "", common.Networking{PublicIPv6: new(true)}, nil, options.Selection{})
	typ := vendors.CatalogType{APIReference: "m7i.large"}
	if why := e.d.RefuseSettings(s, typ); why != "" {
		t.Fatalf("m7i.large is refused before: %q", why)
	}
	e.acct.Fail(fake.Failure{Op: "RunInstances", Code: "UnsupportedOperation",
		Message: "IPv6 addresses are not supported on m7i.large"})
	before := e.d.NodeOptionsEpoch()
	req := request(testRegion, testZone, "m7i.large", vendors.CapacitySpot)
	req.Settings = s
	_, err := e.d.CreateInstance(context.Background(), req)
	if !vendors.IsClass(err, vendors.InvalidOffering) || !vendors.IsClassScoped(err) {
		t.Errorf("EC2's IPv6 refusal: %v, want a class-scoped InvalidOffering", err)
	}
	if e.d.NodeOptionsEpoch() == before {
		t.Error("the epoch of the node options did not move")
	}
	if why := e.d.RefuseSettings(s, typ); why == "" {
		t.Error("the type is still offered to a NodeClass with publicIPv6")
	}
}

func tagOf(t *testing.T, e *env, ref vendors.InstanceRef, k vendors.TagKey) string {
	t.Helper()
	inst, err := e.d.GetInstance(context.Background(), ref)
	if err != nil {
		t.Fatal(err)
	}
	return inst.Tags[k]
}
