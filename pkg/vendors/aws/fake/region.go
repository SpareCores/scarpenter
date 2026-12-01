/*
This Source Code Form is subject to the terms of the Mozilla Public
License, v. 2.0. If a copy of the MPL was not distributed with this
file, You can obtain one at https://mozilla.org/MPL/2.0/.
*/

package fake

import (
	"fmt"
	"maps"
	"net/netip"
	"slices"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/ec2/types"
)

// InstanceType is an instance type of the account's catalog.
type InstanceType struct {
	Name  string
	VCPUs int32
	// Arch is x86_64 (default) or arm64.
	Arch string
	// ENAExpress, Burstable and Nitro describe the type; a burstable type has
	// no cluster placement groups.
	ENAExpress bool
	Burstable  bool
	NonNitro   bool
	// NoIPv6 is a type without IPv6 addresses (NetworkInfo.Ipv6Supported false:
	// m3); RunInstances refuses an interface that asks for one.
	NoIPv6 bool
	// LocalDisks of NVMe instance store, DiskGB each.
	LocalDisks int32
	DiskGB     int64
}

type vpc struct {
	id, cidr string
	// ipv6 is the Amazon-provided /56 of the VPC, "" without one.
	ipv6      string
	isDefault bool
	// ipv6Pending is how many more DescribeVpcs calls show the block as associating.
	ipv6Pending int
	tags        map[string]string
}

type subnet struct {
	id, vpc, az, cidr string
	// ipv6 is the /64 of the subnet, "" without one.
	ipv6         string
	defaultForAZ bool
	// ipv6Associating shows the subnet's block as associating.
	ipv6Associating bool
	free            int32
	tags            map[string]string
	mapPublic       bool
}

type sgRule struct {
	protocol         string
	from, to         int32
	cidr, cidr6, grp string
}

type sg struct {
	id, name, vpc, desc string
	tags                map[string]string
	ingress             []sgRule
}

type placementGroup struct {
	id, name, strategy string
	partitions         int32
	tags               map[string]string
}

type igw struct {
	id, vpc string
	tags    map[string]string
}

type routeTable struct {
	id, vpc string
	main    bool
	subnets map[string]string // association ID -> subnet
	routes  []string
	tags    map[string]string
}

type volume struct {
	id   string
	tags map[string]string
	// keep says the volume stays, detached, when its instance terminates
	// (DeleteOnTermination false).
	keep bool
}

type instance struct {
	id, typ, az, subnet, vpc, ami, token, tokenHash, userData string
	lifecycle                                                 string // "" or spot
	state                                                     types.InstanceStateName
	launched, terminatedAt                                    time.Time
	tags                                                      map[string]string
	groups                                                    []string
	pg, tenancy, privateIP, publicIP, root                    string
	ipv6                                                      string
	volumes                                                   []string
	metadata                                                  *types.InstanceMetadataOptionsResponse
	owner                                                     string
	spotRequest                                               string
	stateReason                                               string // the StateReason.Code
}

type spotRequest struct {
	id, instance, typ string
	state             string
	created           time.Time
	closeAt           time.Time
}

// Image is an AMI.
type Image struct {
	ID, Name, Owner string
	// Arch is x86_64 (default) or arm64.
	Arch string
	// State is available (default) or pending.
	State      string
	RootDevice string
	RootGiB    int32
	// Tags, Description and Created (zero: a fixed time) are what DescribeImages
	// returns and filters on; Deprecated images are left out of a listing without
	// IncludeDeprecated.
	Tags        map[string]string
	Description string
	Created     time.Time
	Deprecated  bool
	// SourceImageID and SourceRegion say which image this one was copied from
	// (set by CopyImage); StateMessage is the reason shown for a failed image.
	SourceImageID, SourceRegion, StateMessage string
	// ReadyAt is when a pending copy becomes available, on the account's clock;
	// zero leaves a pending image pending.
	ReadyAt time.Time
	// LastLaunched is what the image attribute lastLaunchedTime answers; a
	// RunInstances from the image sets it.
	LastLaunched time.Time
	// snapshots are the IDs of the snapshots the image owns.
	snapshots []string
}

// snapshot is an EBS snapshot, kept for the images a copy made.
type snapshot struct {
	id      string
	tags    map[string]string
	started time.Time
}

// CapacityReservation is an On-Demand Capacity Reservation.
type CapacityReservation struct {
	ID, Type, AZ string
	Total, Free  int32
	// State is active (default), expired, cancelled.
	State string
	// Kind is default (an ODCR) or capacity-block.
	Kind string
}

type region struct {
	name     string
	disabled bool
	azs      []AZ
	vpcs     map[string]*vpc
	subnets  map[string]*subnet
	sgs      map[string]*sg
	pgs      map[string]*placementGroup
	igws     map[string]*igw
	attached map[string]string // igw -> vpc
	rts      map[string]*routeTable
	insts    []*instance
	spot     []*spotRequest
	volumes  map[string]*volume
	images   map[string]*Image
	snaps    map[string]*snapshot
	copies   map[string]copyToken // CopyImage ClientToken -> image
	crs      []*CapacityReservation
	offered  map[string]map[string]bool // type -> zone ID -> offered
	quotas   map[string]float64
	tokens   map[string]*instance
	rtTokens map[string]*routeTable
	cidrNext int
}

func (a *Account) addRegionLocked(s RegionSpec) {
	r := &region{
		name: s.Name, disabled: s.Disabled, azs: s.AZs, vpcs: map[string]*vpc{}, subnets: map[string]*subnet{},
		sgs: map[string]*sg{}, pgs: map[string]*placementGroup{}, igws: map[string]*igw{}, attached: map[string]string{},
		rts: map[string]*routeTable{}, volumes: map[string]*volume{}, images: map[string]*Image{}, snaps: map[string]*snapshot{}, copies: map[string]copyToken{},
		offered: map[string]map[string]bool{}, quotas: map[string]float64{}, tokens: map[string]*instance{}, rtTokens: map[string]*routeTable{},
	}
	for i := range r.azs {
		if r.azs[i].Type == "" {
			r.azs[i].Type = "availability-zone"
		}
		if r.azs[i].OptIn == "" {
			r.azs[i].OptIn = "opt-in-not-required"
		}
	}
	maps.Copy(r.quotas, defaultQuotas)
	a.regions[s.Name] = r
	a.order = append(a.order, s.Name)
	if !s.NoDefaultVPC {
		v := a.newVPC(r, "172.31.0.0/16", map[string]string{})
		v.isDefault = true
		if s.DefaultVPCIPv6 {
			v.ipv6 = a.newIPv6Block()
		}
		g := &igw{id: a.id("igw"), vpc: v.id, tags: map[string]string{}}
		r.igws[g.id] = g
		r.attached[g.id] = v.id
		for i, az := range r.azs {
			if az.Type != "availability-zone" {
				continue
			}
			sn := a.newSubnet(r, v, az.Name, fmt.Sprintf("172.31.%d.0/20", i*16), map[string]string{})
			sn.defaultForAZ, sn.mapPublic = true, true
			if s.DefaultVPCIPv6 {
				sn.ipv6 = subnetIPv6(v.ipv6, i)
			}
		}
	}
}

func (a *Account) newVPC(r *region, cidr string, tags map[string]string) *vpc {
	v := &vpc{id: a.id("vpc"), cidr: cidr, tags: tags}
	r.vpcs[v.id] = v
	// A VPC comes with a main route table and a default security group.
	rt := &routeTable{id: a.id("rtb"), vpc: v.id, main: true, subnets: map[string]string{}, tags: map[string]string{}}
	r.rts[rt.id] = rt
	d := &sg{id: a.id("sg"), name: "default", vpc: v.id, desc: "default VPC security group", tags: map[string]string{}}
	d.ingress = []sgRule{{protocol: "-1", grp: d.id}}
	r.sgs[d.id] = d
	return v
}

func (a *Account) newSubnet(r *region, v *vpc, az, cidr string, tags map[string]string) *subnet {
	s := &subnet{id: a.id("subnet"), vpc: v.id, az: az, cidr: cidr, free: 4091, tags: tags}
	r.subnets[s.id] = s
	return s
}

// SetInstanceTypes sets the account's instance types (every region offers them
// in every zone until SetOffering says otherwise).
func (a *Account) SetInstanceTypes(ts []InstanceType) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.types = slices.Clone(ts)
}

func (a *Account) typeOf(name string) (InstanceType, bool) {
	for _, t := range a.types {
		if t.Name == name {
			return t, true
		}
	}
	return InstanceType{}, false
}

// SetOffering says in which zones (zone IDs) of the region the type is
// offered; a type never mentioned is offered in every zone.
func (a *Account) SetOffering(regionName, typ string, zoneIDs ...string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	r := a.regions[regionName]
	m := map[string]bool{}
	for _, z := range zoneIDs {
		m[z] = true
	}
	r.offered[typ] = m
}

func (r *region) zoneByName(name string) (AZ, bool) {
	for _, z := range r.azs {
		if z.Name == name {
			return z, true
		}
	}
	return AZ{}, false
}

// AddImage registers an image in the region.
func (a *Account) AddImage(regionName string, img Image) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if img.Arch == "" {
		img.Arch = "x86_64"
	}
	if img.State == "" {
		img.State = "available"
	}
	if img.RootDevice == "" {
		img.RootDevice = "/dev/xvda"
	}
	if img.RootGiB == 0 {
		img.RootGiB = 8
	}
	a.regions[regionName].images[img.ID] = &img
}

// RemoveImages deletes every image of the region (a region the vendor publishes
// no image in).
func (a *Account) RemoveImages(regionName string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	r := a.regions[regionName]
	r.images = map[string]*Image{}
}

// AddSnapshot registers a snapshot of the account that no image owns (what a
// deleted image can leave behind); started is its start time.
func (a *Account) AddSnapshot(regionName, id string, tags map[string]string, started time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.regions[regionName].snaps[id] = &snapshot{id: id, tags: maps.Clone(tags), started: started}
}

// Snapshots returns the snapshots of the region: ID to tags.
func (a *Account) Snapshots(regionName string) map[string]map[string]string {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := map[string]map[string]string{}
	for id, s := range a.regions[regionName].snaps {
		out[id] = maps.Clone(s.tags)
	}
	return out
}

// AddCapacityReservation registers a capacity reservation.
func (a *Account) AddCapacityReservation(regionName string, cr CapacityReservation) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if cr.State == "" {
		cr.State = "active"
	}
	if cr.Kind == "" {
		cr.Kind = "default"
	}
	a.regions[regionName].crs = append(a.regions[regionName].crs, &cr)
}

// SetQuota sets the applied value of an EC2 quota in the region.
func (a *Account) SetQuota(regionName, code string, value float64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.regions[regionName].quotas[code] = value
}

// RemoveQuota makes the quota unknown to Service Quotas in the region.
func (a *Account) RemoveQuota(regionName, code string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.regions[regionName].quotas, code)
}

// SetFreeAddresses sets the free addresses of a subnet.
func (a *Account) SetFreeAddresses(regionName, subnetID string, n int32) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.regions[regionName].subnets[subnetID].free = n
}

// DefaultSubnets returns the IDs of the default VPC's default subnets by zone
// name.
func (a *Account) DefaultSubnets(regionName string) map[string]string {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := map[string]string{}
	for id, s := range a.regions[regionName].subnets {
		if s.defaultForAZ {
			out[s.az] = id
		}
	}
	return out
}

// Regions returns the names of the account's regions, in creation order.
func (a *Account) Regions() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.order)
}

// newIPv6Block returns a fresh Amazon-provided /56.
func (a *Account) newIPv6Block() string {
	a.nextID++
	return fmt.Sprintf("2600:1f00:%x:%x00::/56", a.nextID>>8, a.nextID&0xff)
}

// subnetIPv6 returns the /64 with the index inside the /56 of a VPC.
func subnetIPv6(vpc56 string, index int) string {
	p := netip.MustParsePrefix(vpc56)
	b := p.Addr().As16()
	b[7] = byte(index)
	return netip.PrefixFrom(netip.AddrFrom16(b), 64).String()
}

// TagDefaultResources adds tags to the region's default VPC, its default security
// groups and its main route tables, which nobody can tag in this fake through the API:
// for tests of tools that must never delete them even when they carry a tag that selects
// them (a hostile or mistaken tag on the account's defaults).
func (a *Account) TagDefaultResources(regionName string, tags map[string]string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	r := a.regions[regionName]
	for _, v := range r.vpcs {
		if v.isDefault {
			maps.Copy(v.tags, tags)
		}
	}
	for _, g := range r.sgs {
		if g.name == "default" {
			maps.Copy(g.tags, tags)
		}
	}
	for _, t := range r.rts {
		if t.main {
			maps.Copy(t.tags, tags)
		}
	}
}

// RemoveDefaultVPC deletes the region's default VPC with everything that comes
// with it (subnets, internet gateway, main route table, default security group):
// a region as an account that deleted its default VPC has it, which no API call
// of the fake can do (the dependencies of a default VPC are not deletable one by one).
func (a *Account) RemoveDefaultVPC(regionName string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	r := a.regions[regionName]
	for id, v := range r.vpcs {
		if !v.isDefault {
			continue
		}
		for sid, s := range r.subnets {
			if s.vpc == id {
				delete(r.subnets, sid)
			}
		}
		for gid, vid := range r.attached {
			if vid == id {
				delete(r.attached, gid)
				delete(r.igws, gid)
			}
		}
		for tid, t := range r.rts {
			if t.vpc == id {
				delete(r.rts, tid)
			}
		}
		for gid, g := range r.sgs {
			if g.vpc == id {
				delete(r.sgs, gid)
			}
		}
		delete(r.vpcs, id)
	}
}
