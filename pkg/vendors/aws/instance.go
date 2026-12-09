/*
This Source Code Form is subject to the terms of the Mozilla Public
License, v. 2.0. If a copy of the MPL was not distributed with this
file, You can obtain one at https://mozilla.org/MPL/2.0/.
*/

package aws

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"

	awsapi "github.com/SpareCores/scarpenter/pkg/apis/v1alpha1/aws"
	"github.com/SpareCores/scarpenter/pkg/vendors"
)

// defaultRootDevice is Flatcar's root device name, used when the image is not
// known to DescribeImages (a launch with it fails with InvalidAMIID anyway).
const defaultRootDevice = "/dev/xvda"

// launchStates are the states of instances that FindInstance returns:
// everything but terminated and shutting-down (a stopped instance is reported
// terminating, and found, so that it can be deleted).
var launchStates = []string{
	string(ec2types.InstanceStateNamePending), string(ec2types.InstanceStateNameRunning),
	string(ec2types.InstanceStateNameStopping), string(ec2types.InstanceStateNameStopped),
}

// listStates are the states ListInstances returns: everything not terminated,
// shutting-down included (the vendor is deleting it; the garbage collector
// waits for the grace before deleting it again).
var listStates = append(slices.Clone(launchStates), string(ec2types.InstanceStateNameShuttingDown))

// launchResources are the resources of a launch, as Prepare resolved them.
type launchResources struct {
	subnet         string
	groups         []string
	placementGroup string
}

// resourcesOf extracts the subnet, security groups and placement group from the
// prepared resources.
func resourcesOf(p *vendors.Prepared) launchResources {
	var lr launchResources
	if p == nil {
		return lr
	}
	for _, r := range p.Resources {
		switch r.Kind {
		case KindSubnets:
			if lr.subnet == "" {
				lr.subnet = r.ID
			}
		case KindSecurityGroups, KindRunSecurityGroups:
			if !slices.Contains(lr.groups, r.ID) {
				lr.groups = append(lr.groups, r.ID)
			}
		case KindPlacementGroups:
			lr.placementGroup = r.Name
		}
	}
	return lr
}

// CreateInstance implements vendors.Driver: one instance per NodeClaim, whatever
// the offering. Before each launch the NodeClaim's instance in the region is
// looked up by its tags and returned if it exists (an earlier attempt whose
// answer was lost may have created it in another zone or type). The RunInstances
// call carries a ClientToken derived from the NodeClaim's UID and the whole
// request (clientToken): a retry of the same request replays, and a request for
// another offering never reuses the token. EC2 answers a token that met other
// parameters (only the user-data is left out of it) with
// IdempotentParameterMismatch: the NodeClaim's instance is looked up again and
// returned if found, else the call is repeated once with a salted token.
func (d *Driver) CreateInstance(ctx context.Context, req vendors.CreateRequest) (*vendors.Instance, error) {
	if len(req.UserData) > MaxUserData {
		return nil, vendors.NewError(vendors.Fatal, codeUserDataTooLarge, fmt.Errorf(
			"the user-data is %d bytes; EC2 accepts at most %d (a larger cluster CA or Ignition addition does not fit)",
			len(req.UserData), MaxUserData))
	}
	if err := d.checkBareMetalWindow(req.Type); err != nil {
		return nil, vendors.AsPreLaunch(err)
	}
	cl, err := d.clients(ctx, req.Region)
	if err != nil {
		return nil, err
	}
	if inst, err := d.nodeClaimInstance(ctx, req); inst != nil || err != nil {
		return inst, err
	}
	in, err := d.runInput(ctx, req)
	if err != nil {
		return nil, err
	}
	for salt := 1; ; salt++ {
		out, err := cl.EC2.RunInstances(ctx, in)
		if err == nil {
			if len(out.Instances) != 1 {
				return nil, vendors.Errorf(vendors.Fatal, "RunInstances returned %d instances for one", len(out.Instances))
			}
			return toInstance(req.Region, out.Instances[0]), nil
		}
		if !isCode(err, codeIdempotentMismatch) || in.ClientToken == nil {
			return nil, d.launchError(err, in, req)
		}
		// The token met other parameters: the instance it created is the
		// NodeClaim's; with none found the token is spent, use another once.
		if inst, ferr := d.nodeClaimInstance(ctx, req); inst != nil || ferr != nil {
			return inst, ferr
		}
		if salt > 1 {
			// Retryable: the NodeClaim's next Create is a new request, and no
			// offering is to blame.
			return nil, vendors.NewError(vendors.Retryable, codeIdempotentMismatch, err)
		}
		in.ClientToken = aws.String(clientToken(req.IdempotencyKey, in, salt))
	}
}

// nodeClaimInstance is the instance of the NodeClaim in the region, nil when it
// has none. The tag lookup is eventually consistent: an instance created a moment
// ago may not show yet; the token of an identical retry covers that, and
// IdempotentParameterMismatch looks again.
func (d *Driver) nodeClaimInstance(ctx context.Context, req vendors.CreateRequest) (*vendors.Instance, error) {
	claim := req.Tags[vendors.TagNodeClaim]
	if claim == "" {
		return nil, nil
	}
	inst, err := d.FindInstance(ctx, req.Region, map[vendors.TagKey]string{
		vendors.TagCluster: req.Tags[vendors.TagCluster], vendors.TagNodeClaim: claim,
	})
	if err != nil {
		if vendors.IsClass(err, vendors.NotFound) {
			return nil, nil
		}
		return nil, err
	}
	return inst, nil
}

// launchError classifies the error of RunInstances. EC2 refusing IPv6 on a type
// makes the type unfit for the NodeClasses that ask for it (publicIPv6): the type
// table learns it, so that the catalog drops the type for them, and the offering
// is rejected for this NodeClass alone.
func (d *Driver) launchError(err error, in *ec2.RunInstancesInput, req vendors.CreateRequest) error {
	if isCode(err, "InsufficientFreeAddressesInSubnet") && in.NetworkInterfaces != nil {
		d.forgetSubnet(deref(in.NetworkInterfaces[0].SubnetId))
	}
	cerr := classify(err, errContext{instanceType: req.InstanceType, zone: req.Zone})
	if e, ok := errors.AsType[*vendors.Error](cerr); ok && e.Code == codeUnsupportedOperation &&
		strings.Contains(err.Error(), ipv6RefusalText) {
		if d.types.setNoIPv6(req.InstanceType) {
			d.epoch.Add(1)
		}
		return e.AsClassScoped()
	}
	return cerr
}

func deref[T any](p *T) T {
	var zero T
	if p == nil {
		return zero
	}
	return *p
}

// clientToken is the ClientToken of a launch: the hex SHA-256 (64 characters, the
// limit of the token) of the idempotency key, the salt and the whole request
// without its user-data and its token. Every parameter of the request is in it, so
// a request that differs in any of them (zone, subnet, type, capacity type, image,
// tags, ...) never shares a token, and the same request always gets the same one,
// so a retry after a lost answer replays. The user-data is left out because the
// rendering can change between two Creates of a NodeClaim, and a retry must still
// return the instance the first one created. The salt is 0 except for the retry
// after an IdempotentParameterMismatch whose token has no instance.
func clientToken(key string, in *ec2.RunInstancesInput, salt int) string {
	c := *in
	c.UserData, c.ClientToken = nil, nil
	raw, _ := json.Marshal(&c)
	h := sha256.New()
	_, _ = fmt.Fprintf(h, "%d:%s|%d|", len(key), key, salt)
	h.Write(raw)
	return hex.EncodeToString(h.Sum(nil))
}

// runInput builds the RunInstances call (overview section 11.4).
func (d *Driver) runInput(ctx context.Context, req vendors.CreateRequest) (*ec2.RunInstancesInput, error) {
	st, err := decodeSettings(req.Settings)
	if err != nil {
		return nil, vendors.NewError(vendors.Fatal, codeInvalidSettings, err)
	}
	lr := resourcesOf(req.Prepared)
	subnetID, err := d.launchSubnet(ctx, req.Region, req.Zone, lr.subnet)
	if err != nil {
		return nil, err
	}
	root := d.rootDevice(ctx, req.Region, req.Image.Ref)
	rv := rootVolume(st)
	if !req.Type.Bootable(string(rv.Type)) {
		return nil, vendors.NotBootable(req.Type, string(rv.Type))
	}
	if want := int64(rv.GiB) * giB; req.Image.RootDiskBytes > want {
		return nil, vendors.NewError(vendors.Fatal, codeInvalidSettings, fmt.Errorf(
			"the root volume of %d GiB is smaller than the image's root disk of %d GiB", rv.GiB,
			(req.Image.RootDiskBytes+giB-1)/giB))
	}
	bdms := []ec2types.BlockDeviceMapping{{DeviceName: aws.String(root), Ebs: ebsDevice(rv)}}
	for i, dv := range dataVolumes(st) {
		bdms = append(bdms, ec2types.BlockDeviceMapping{
			DeviceName: aws.String(dataDeviceName(i)), Ebs: ebsDevice(dataVolume(dv)),
		})
	}
	nif := ec2types.InstanceNetworkInterfaceSpecification{
		DeviceIndex: aws.Int32(0), SubnetId: aws.String(subnetID), Groups: slices.Sorted(slices.Values(lr.groups)),
		AssociatePublicIpAddress: aws.Bool(boolOr(req.Settings.Networking.PublicIPv4, true)),
		DeleteOnTermination:      aws.Bool(true),
	}
	if wantsIPv6(req.Settings) {
		// EC2 refuses an IPv6 address on some types, in every zone; the request
		// is not sent, as the catalog does not offer the type (RefuseSettings).
		if ti, known := d.types.get(req.InstanceType); known && ti.NoIPv6 {
			return nil, vendors.NewError(vendors.InvalidOffering, codeIPv6NotSupported,
				errors.New(noIPv6Reason(req.InstanceType))).AsClassScoped()
		}
		nif.Ipv6AddressCount = aws.Int32(1)
	}
	net, err := decodeNetwork(req.Settings.Network)
	if err != nil {
		return nil, vendors.NewError(vendors.Fatal, codeInvalidSettings, err)
	}
	if x := net.ENAExpress; x != nil && x.Enabled {
		nif.EnaSrdSpecification = &ec2types.EnaSrdSpecificationRequest{
			EnaSrdEnabled:          aws.Bool(true),
			EnaSrdUdpSpecification: &ec2types.EnaSrdUdpSpecificationRequest{EnaSrdUdpEnabled: aws.Bool(boolOr(x.UDP, false))},
		}
	}
	pl, err := decodePlacement(req.Settings.Placement)
	if err != nil {
		return nil, vendors.NewError(vendors.Fatal, codeInvalidSettings, err)
	}
	placement := &ec2types.Placement{AvailabilityZone: aws.String(req.Zone)}
	if lr.placementGroup != "" {
		placement.GroupName = aws.String(lr.placementGroup)
	}
	if pl.Tenancy == awsapi.Tenancy("dedicated") {
		placement.Tenancy = ec2types.TenancyDedicated
	}
	tokens, hops := metadata(st)
	tags := d.instanceTags(req)
	in := &ec2.RunInstancesInput{
		ImageId: aws.String(req.Image.Ref), InstanceType: ec2types.InstanceType(req.InstanceType),
		MinCount: aws.Int32(1), MaxCount: aws.Int32(1),
		UserData:            aws.String(base64.StdEncoding.EncodeToString(req.UserData)),
		BlockDeviceMappings: bdms, NetworkInterfaces: []ec2types.InstanceNetworkInterfaceSpecification{nif},
		Placement: placement,
		MetadataOptions: &ec2types.InstanceMetadataOptionsRequest{
			HttpTokens: ec2types.HttpTokensState(tokens), HttpPutResponseHopLimit: aws.Int32(hops),
			HttpEndpoint:         ec2types.InstanceMetadataEndpointStateEnabled,
			InstanceMetadataTags: ec2types.InstanceMetadataTagsStateDisabled,
		},
		InstanceInitiatedShutdownBehavior: ec2types.ShutdownBehaviorTerminate,
		TagSpecifications: []ec2types.TagSpecification{
			{ResourceType: ec2types.ResourceTypeInstance, Tags: tags},
			{ResourceType: ec2types.ResourceTypeVolume, Tags: tags},
			{ResourceType: ec2types.ResourceTypeNetworkInterface, Tags: tags},
		},
	}
	if req.CapacityType == vendors.CapacitySpot {
		// The IAM policy allows RunInstances on the spot request only with the
		// cluster tag, so the request is tagged too (EC2 refuses the tags of a
		// spot request on an on-demand launch).
		in.TagSpecifications = append(in.TagSpecifications, ec2types.TagSpecification{
			ResourceType: ec2types.ResourceTypeSpotInstancesRequest, Tags: tags,
		})
		in.InstanceMarketOptions = &ec2types.InstanceMarketOptionsRequest{
			MarketType: ec2types.MarketTypeSpot,
			SpotOptions: &ec2types.SpotMarketOptions{
				SpotInstanceType:             ec2types.SpotInstanceTypeOneTime,
				InstanceInterruptionBehavior: ec2types.InstanceInterruptionBehaviorTerminate,
			},
		}
	}
	if st.InstanceProfile != "" {
		in.IamInstanceProfile = &ec2types.IamInstanceProfileSpecification{Name: aws.String(st.InstanceProfile)}
	}
	if req.IdempotencyKey != "" {
		in.ClientToken = aws.String(clientToken(req.IdempotencyKey, in, 0))
	}
	return in, nil
}

// dataDeviceName names the device of the i-th extra volume: /dev/sdf, /dev/sdg,
// ... (the names EC2 recommends for data volumes; Nitro instances show them as
// NVMe devices, which the first-boot unit finds by serial).
func dataDeviceName(i int) string { return fmt.Sprintf("/dev/sd%c", 'f'+i) }

// ebsDevice is the EBS part of a block device mapping. Volumes are always
// deleted with the instance.
func ebsDevice(v volume) *ec2types.EbsBlockDevice {
	e := &ec2types.EbsBlockDevice{
		VolumeType: ec2types.VolumeType(v.Type), VolumeSize: aws.Int32(v.GiB), Encrypted: aws.Bool(v.Encrypted),
		DeleteOnTermination: aws.Bool(true),
	}
	if v.IOPS != nil && (v.Type == awsapi.VolumeTypeGP3 || v.Type == awsapi.VolumeTypeIO1 ||
		v.Type == awsapi.VolumeTypeIO2) {
		e.Iops = v.IOPS
	}
	if v.Throughput != nil && v.Type == awsapi.VolumeTypeGP3 {
		e.Throughput = v.Throughput
	}
	if v.Encrypted && v.KMSKeyID != "" {
		e.KmsKeyId = aws.String(v.KMSKeyID)
	}
	return e
}

// instanceTags are the tags of the instance, its volumes and its network
// interface: the NodeClass's own tags, the logical tags and Name=<nodeclaim>.
// The logical tags win over the NodeClass's.
func (d *Driver) instanceTags(req vendors.CreateRequest) []ec2types.Tag {
	m := map[string]string{}
	maps.Copy(m, req.ExtraTags)
	if name := req.Tags[vendors.TagNodeClaim]; name != "" {
		m["Name"] = name
	}
	for k, v := range req.Tags {
		m[d.TagKey(k)] = v
	}
	return tagList(m)
}

// tagList converts a map to SDK tags in a fixed order.
func tagList(m map[string]string) []ec2types.Tag {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	out := make([]ec2types.Tag, 0, len(keys))
	for _, k := range keys {
		out = append(out, ec2types.Tag{Key: aws.String(k), Value: aws.String(m[k])})
	}
	return out
}

// rootDevice returns the root device name of the image (cached); a missing or
// unreadable image falls back to Flatcar's /dev/xvda.
func (d *Driver) rootDevice(ctx context.Context, region, ami string) string {
	key := region + "/" + ami
	d.mu.Lock()
	if r, ok := d.roots[key]; ok {
		d.mu.Unlock()
		return r
	}
	d.mu.Unlock()
	cl, err := d.clients(ctx, region)
	if err != nil {
		return defaultRootDevice
	}
	out, err := cl.EC2.DescribeImages(ctx, &ec2.DescribeImagesInput{ImageIds: []string{ami}})
	if err != nil || len(out.Images) != 1 || deref(out.Images[0].RootDeviceName) == "" {
		return defaultRootDevice
	}
	name := *out.Images[0].RootDeviceName
	d.mu.Lock()
	d.roots[key] = name
	d.mu.Unlock()
	return name
}

// toInstance converts an EC2 instance.
func toInstance(region string, in ec2types.Instance) *vendors.Instance {
	inst := &vendors.Instance{
		Ref: vendors.NewInstanceRef(region, deref(in.InstanceId)), Region: region, Type: string(in.InstanceType),
		CapacityType: vendors.CapacityOnDemand, State: stateOf(in.State), Tags: map[vendors.TagKey]string{},
	}
	if in.Placement != nil {
		inst.Zone = deref(in.Placement.AvailabilityZone)
	}
	if in.InstanceLifecycle == ec2types.InstanceLifecycleTypeSpot {
		inst.CapacityType = vendors.CapacitySpot
	}
	if in.LaunchTime != nil {
		inst.CreatedAt = *in.LaunchTime
		// EC2 bills per second (with a 60 s minimum), so retention never
		// applies; the stamp is still reported correctly.
		inst.BillingStart = *in.LaunchTime
	}
	byName := map[string]string{}
	for _, t := range in.Tags {
		byName[deref(t.Key)] = deref(t.Value)
	}
	for _, k := range vendors.TagKeys {
		if v, ok := byName[vendors.DefaultTagKey(k)]; ok {
			inst.Tags[k] = v
		}
	}
	inst.Addresses = addressesOf(in)
	setPublic(inst, in)
	if inst.Gone() {
		inst.GoneReason = goneReasonOf(in)
	}
	return inst
}

// stateOf maps an EC2 state: stopping and stopped instances are terminating, like
// shutting-down ones. A stopped instance is not coming back and still costs for its
// volumes, so the core deletes it after the terminating grace. A guest poweroff
// terminates the instance (InstanceInitiatedShutdownBehavior), so stopped arises
// only from a StopInstances call outside SCarpenter.
func stateOf(s *ec2types.InstanceState) string {
	if s == nil {
		return vendors.StatePending
	}
	switch s.Name {
	case ec2types.InstanceStateNamePending:
		return vendors.StatePending
	case ec2types.InstanceStateNameShuttingDown, ec2types.InstanceStateNameStopping, ec2types.InstanceStateNameStopped:
		return vendors.StateTerminating
	case ec2types.InstanceStateNameTerminated:
		return vendors.StateTerminated
	}
	return vendors.StateRunning
}

// addressesOf lists the instance's addresses: the private and public IPv4
// addresses and the IPv6 addresses of every network interface. The serving
// certificate approver checks the node's IP SANs against them.
func addressesOf(in ec2types.Instance) []string {
	var out []string
	add := func(a *string) {
		if a != nil && *a != "" && !slices.Contains(out, *a) {
			out = append(out, *a)
		}
	}
	add(in.PrivateIpAddress)
	add(in.PublicIpAddress)
	for _, ni := range in.NetworkInterfaces {
		add(ni.PrivateIpAddress)
		for _, p := range ni.PrivateIpAddresses {
			add(p.PrivateIpAddress)
			if p.Association != nil {
				add(p.Association.PublicIp)
			}
		}
		if ni.Association != nil {
			add(ni.Association.PublicIp)
		}
		for _, v6 := range ni.Ipv6Addresses {
			add(v6.Ipv6Address)
		}
	}
	return out
}

// setPublic records the public addresses: the instance's public IPv4 and the
// public IPs associated with its interfaces, then an IPv6 address (EC2 IPv6
// addresses are global). With several, the primary one of the interface with the
// lowest device index wins, so that the choice does not depend on the order of
// the API's answer.
func setPublic(inst *vendors.Instance, in ec2types.Instance) {
	inst.SetPublic(deref(in.PublicIpAddress))
	nis := slices.Clone(in.NetworkInterfaces)
	slices.SortStableFunc(nis, func(a, b ec2types.InstanceNetworkInterface) int {
		return deviceIndex(a) - deviceIndex(b)
	})
	for _, ni := range nis {
		if ni.Association != nil {
			inst.SetPublic(deref(ni.Association.PublicIp))
		}
	}
	for _, ni := range nis {
		v6s := slices.Clone(ni.Ipv6Addresses)
		slices.SortStableFunc(v6s, func(a, b ec2types.InstanceIpv6Address) int {
			return primary(b.IsPrimaryIpv6) - primary(a.IsPrimaryIpv6)
		})
		for _, v6 := range v6s {
			inst.SetPublic(deref(v6.Ipv6Address))
		}
	}
}

func deviceIndex(ni ec2types.InstanceNetworkInterface) int {
	if ni.Attachment == nil {
		return 0
	}
	return int(deref(ni.Attachment.DeviceIndex))
}

func primary(p *bool) int {
	if p != nil && *p {
		return 1
	}
	return 0
}

// describeInstances reads every page of a DescribeInstances call.
func (d *Driver) describeInstances(ctx context.Context, region string, in *ec2.DescribeInstancesInput,
) ([]ec2types.Instance, error) {
	cl, err := d.clients(ctx, region)
	if err != nil {
		return nil, err
	}
	var out []ec2types.Instance
	for {
		res, err := cl.EC2.DescribeInstances(ctx, in)
		if err != nil {
			return nil, classify(err, errContext{})
		}
		for _, r := range res.Reservations {
			out = append(out, r.Instances...)
		}
		if res.NextToken == nil {
			return out, nil
		}
		in.NextToken = res.NextToken
	}
}

// GetInstance implements vendors.Driver; terminated instances are returned
// (EC2 keeps them visible for about an hour).
func (d *Driver) GetInstance(ctx context.Context, ref vendors.InstanceRef) (*vendors.Instance, error) {
	id := ref.ID()
	if id == "" {
		return nil, vendors.Errorf(vendors.NotFound, "the instance reference %q has no instance ID", ref)
	}
	// A region the account cannot use holds none of its instances: a stale or
	// malformed reference is NotFound, never Fatal.
	if !d.knownRegion(ctx, ref.Region()) {
		return nil, vendors.Errorf(vendors.NotFound, "the instance reference %q names a region the account cannot use", ref)
	}
	insts, err := d.describeInstances(ctx, ref.Region(), &ec2.DescribeInstancesInput{InstanceIds: []string{id}})
	if err != nil {
		return nil, err
	}
	if len(insts) == 0 {
		return nil, vendors.Errorf(vendors.NotFound, "instance %s does not exist", ref)
	}
	return toInstance(ref.Region(), insts[0]), nil
}

// tagFilters are the EC2 filters for logical tags.
func (d *Driver) tagFilters(tags map[vendors.TagKey]string) []ec2types.Filter {
	var out []ec2types.Filter
	for _, k := range vendors.TagKeys {
		if v, ok := tags[k]; ok {
			out = append(out, ec2types.Filter{Name: aws.String("tag:" + d.TagKey(k)), Values: []string{v}})
		}
	}
	return out
}

func (d *Driver) instanceFilters(tags map[vendors.TagKey]string) []ec2types.Filter {
	return append(d.tagFilters(tags), ec2types.Filter{Name: aws.String("instance-state-name"), Values: launchStates})
}

// FindInstance implements vendors.Driver: the newest instance with all the
// tags that is not terminated or shutting down.
func (d *Driver) FindInstance(
	ctx context.Context, region string, tags map[vendors.TagKey]string) (*vendors.Instance, error,
) {
	if !d.knownRegion(ctx, region) {
		return nil, vendors.Errorf(vendors.NotFound, "the account cannot use the region %q", region)
	}
	insts, err := d.describeInstances(ctx, region, &ec2.DescribeInstancesInput{Filters: d.instanceFilters(tags)})
	if err != nil {
		return nil, err
	}
	var best *ec2types.Instance
	for i := range insts {
		if best == nil || deref(insts[i].LaunchTime).After(deref(best.LaunchTime)) {
			best = &insts[i]
		}
	}
	if best == nil {
		return nil, vendors.Errorf(vendors.NotFound, "no instance in %s has the tags %v", region, tags)
	}
	return toInstance(region, *best), nil
}

// ListInstances implements vendors.Driver: every instance that is not terminated,
// the terminating ones (shutting down, stopping, stopped) included. Regions the
// account cannot use have no instances.
func (d *Driver) ListInstances(ctx context.Context, regions []string, tags map[vendors.TagKey]string,
) ([]*vendors.Instance, error) {
	var out []*vendors.Instance
	for _, region := range regions {
		if !d.knownRegion(ctx, region) {
			continue
		}
		filters := append(d.tagFilters(tags),
			ec2types.Filter{Name: aws.String("instance-state-name"), Values: listStates})
		insts, err := d.describeInstances(ctx, region, &ec2.DescribeInstancesInput{Filters: filters})
		if err != nil {
			return nil, fmt.Errorf("listing the instances of %s: %w", region, err)
		}
		for _, i := range insts {
			if inst := toInstance(region, i); inst.State != vendors.StateTerminated {
				out = append(out, inst)
			}
		}
	}
	return out, nil
}

// DeleteInstance implements vendors.Driver: an instance that does not exist or is
// already terminated is success. An instance that does not carry this cluster's
// tag is not ours (a wrong or tampered instance reference must not terminate a
// foreign instance when the credentials are broader than the documented policy)
// and is refused with a Fatal error.
func (d *Driver) DeleteInstance(ctx context.Context, ref vendors.InstanceRef) error {
	id := ref.ID()
	if id == "" || !d.knownRegion(ctx, ref.Region()) {
		return nil
	}
	cl, err := d.clients(ctx, ref.Region())
	if err != nil {
		return err
	}
	out, err := cl.EC2.DescribeInstances(ctx, &ec2.DescribeInstancesInput{InstanceIds: []string{id}})
	if err != nil {
		if isCode(err, "InvalidInstanceID.NotFound", "InvalidInstanceID.Malformed") {
			return nil
		}
		return classify(err, errContext{})
	}
	seen := false
	for _, r := range out.Reservations {
		for _, i := range r.Instances {
			seen = true
			inst := toInstance(ref.Region(), i)
			if inst.State == vendors.StateTerminated {
				return nil
			}
			if d.cfg.ClusterName == "" || inst.Tags[vendors.TagCluster] != d.cfg.ClusterName {
				return vendors.Errorf(vendors.Fatal, "the instance %s does not carry the tag of cluster %q and is not terminated",
					ref, d.cfg.ClusterName)
			}
		}
	}
	if !seen {
		// Nothing came back to check the ownership of: there is nothing to terminate.
		return nil
	}
	if _, err := cl.EC2.TerminateInstances(ctx, &ec2.TerminateInstancesInput{InstanceIds: []string{id}}); err != nil {
		if isCode(err, "InvalidInstanceID.NotFound", "InvalidInstanceID.Malformed") {
			return nil
		}
		return classify(err, errContext{})
	}
	return nil
}

// knownRegion says whether the account can use the region (it is listed by
// DescribeRegions); a failure to list is taken as known, so that a transient
// error surfaces from the call itself.
func (d *Driver) knownRegion(ctx context.Context, region string) bool {
	regions, err := d.Regions(ctx)
	if err != nil {
		return strings.TrimSpace(region) != ""
	}
	return slices.ContainsFunc(regions, func(r vendors.Region) bool { return r.Name == region })
}

// ListsPerRegion implements vendors.RegionLister.
func (d *Driver) ListsPerRegion() {}
