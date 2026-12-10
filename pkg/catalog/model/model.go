/*
This Source Code Form is subject to the terms of the Mozilla Public
License, v. 2.0. If a copy of the MPL was not distributed with this
file, You can obtain one at https://mozilla.org/MPL/2.0/.
*/

// Package model is the vendor-neutral data model between a catalog source
// (Keeper, a static file) and the code that builds Karpenter instance types
// from it (pkg/catalog, pkg/catalog/labels). It has no dependency on Keeper's
// wire types.
package model

import (
	"strings"
	"time"

	"github.com/SpareCores/scarpenter/pkg/apis/v1alpha1"
)

// Capacity types of an offering (Karpenter's karpenter.sh/capacity-type).
const (
	CapacityOnDemand = "on-demand"
	CapacitySpot     = "spot"
)

// Architectures, as Kubernetes names them.
const (
	ArchAMD64 = "amd64"
	ArchARM64 = "arm64"
)

// AcceleratorGPU is the accelerator type of GPUs (upper case, as the catalog
// reads Keeper's accelerator_type).
const AcceleratorGPU = "GPU"

// Server is one instance type of a vendor, with the hardware facts Keeper has.
// Nullable facts are pointers; units are Spare Cores' own.
type Server struct {
	Vendor string
	// ID is the vendor-scoped server id of the data source; prices refer to it.
	ID string
	// APIReference is the vendor's name of the instance type.
	APIReference string
	// Family is Keeper's series, else its family (see catalog.familyOf).
	Family string
	// KeeperFamily is Keeper's own family column, the broad class ("General
	// Purpose", "Dedicated Metal GPU"), which Family hides where a series exists.
	KeeperFamily string

	VCPUs         int
	CPUCores      *int
	CPUAllocation string
	// Hypervisor is Keeper's hypervisor as one of the v1alpha1.Hypervisor*
	// values; empty when Keeper has none or an unrecognised one (see
	// NormalizeHypervisor).
	Hypervisor string
	// Arch is amd64 or arm64.
	Arch            string
	CPUManufacturer string
	CPUFamily       string
	// CPUSpeedGHz is the clock speed.
	CPUSpeedGHz *float64
	CPUFlags    []string
	// CPUL2PerCoreKiB and CPUL3KiB are cache sizes in KiB; L3 is the total.
	CPUL2PerCoreKiB *float64
	CPUL3KiB        *float64
	// CPUL1dPerCoreKiB, CPUL1iPerCoreKiB, CPUL3CacheKiB (one L3 cache) and
	// CPUL3CacheTotalKiB are Keeper's cache columns as they are, which selection
	// profiles filter on (CPUL3KiB is the label source: the total, else one
	// cache).
	CPUL1dPerCoreKiB   *float64
	CPUL1iPerCoreKiB   *float64
	CPUL3CacheKiB      *float64
	CPUL3CacheTotalKiB *float64

	MemoryMiB float64

	AcceleratorCount        float64
	AcceleratorType         string
	AcceleratorManufacturer string
	AcceleratorModel        string
	AcceleratorMemoryMiB    *float64
	// AcceleratorFamily and AcceleratorMemoryMinMiB (per device) are read by
	// selection profiles only; AcceleratorMemoryMiB is the total.
	AcceleratorFamily       string
	AcceleratorMemoryMinMiB *float64

	NetworkBaselineGbps *float64
	NetworkPeakGbps     *float64

	// LocalStorageGB is the bundled local disk in GB (0: none); LocalStorageCount
	// the number of disks when the source lists them (0: unknown or none).
	LocalStorageGB    float64
	LocalStorageCount int

	// CompatibleStorage are the names of the vendor's storage types the server
	// can attach (Keeper's compatible_storage_ids); empty: unknown.
	CompatibleStorage []string
	// BootableStorage are the names of the storage types the server can boot
	// from: nil is unknown, empty non-nil is the server's own local disk only.
	BootableStorage []string
}

// Key identifies a server across the catalog.
type Key struct {
	Vendor string
	ID     string
}

// HasGPU says whether the server has GPUs: the condition the catalog's NVIDIA
// driver selection starts from, and that a driver's guard shares.
func (s *Server) HasGPU() bool {
	return s.AcceleratorType == AcceleratorGPU && s.AcceleratorCount > 0
}

// IsBareMetal says whether Keeper's hypervisor is bare metal.
func (s *Server) IsBareMetal() bool { return s.Hypervisor == v1alpha1.HypervisorBareMetal }

// NormalizeHypervisor turns Keeper's hypervisor ("Bare metal", "Nitro", "KVM",
// "Hyper-V", or the enum spelling BARE_METAL, HYPER_V) into the value of the
// hypervisor label. Case, spaces, underscores and hyphens do not matter. Empty
// is unknown, and so is a name this version does not know.
func NormalizeHypervisor(s string) string {
	switch strings.NewReplacer(" ", "", "_", "", "-", "").Replace(strings.ToLower(s)) {
	case "baremetal":
		return v1alpha1.HypervisorBareMetal
	case "nitro":
		return v1alpha1.HypervisorNitro
	case "xen":
		return v1alpha1.HypervisorXen
	case "kvm":
		return v1alpha1.HypervisorKVM
	case "hyperv":
		return v1alpha1.HypervisorHyperV
	}
	return ""
}

// Key returns the server's key.
func (s *Server) Key() Key { return Key{Vendor: s.Vendor, ID: s.ID} }

// Region is a vendor region with the location facts of Keeper's region table.
type Region struct {
	Vendor string
	// ID is the source's region id (what queries and prices use).
	ID string
	// Name is the vendor's name of the region (topology.kubernetes.io/region).
	Name    string
	Aliases []string
	Active  bool

	// CountryID is the ISO country code, upper case as in Keeper.
	CountryID string
	City      string
	State     string
	// GreenEnergy is nil when unknown.
	GreenEnergy *bool
}

// Zone is a vendor zone of the source's zone table.
type Zone struct {
	Vendor   string
	RegionID string
	// ID is the source's zone id (the portable one on AWS, ADR-009).
	ID     string
	Name   string
	Active bool
}

// Price is the hourly USD price of one server in one zone with one capacity
// type. ZoneID is empty for a region-level price.
type Price struct {
	Vendor       string
	RegionID     string
	ZoneID       string
	ServerID     string
	CapacityType string
	USDPerHour   float64
}

// Vendor is a vendor row of the source's vendor table, with the billing facts.
// Nullable facts are pointers: a null is unknown, not zero.
type Vendor struct {
	ID     string
	Active bool

	// BillingIncrementSeconds is the granularity compute is billed in.
	BillingIncrementSeconds *int
	// MinimumBillingSeconds is the minimum billed duration of a run.
	MinimumBillingSeconds *int
	// StoppedServerCharged says whether a stopped server is still charged.
	StoppedServerCharged *bool
	// BillingComment is free text on billing exceptions.
	BillingComment string
}

// StoragePrice is a row of the source's storage price table: the USD price of
// a GB of a storage type in a region per Unit ("GB/month"). RegionID is the
// vendor's name of the region (Region.Name; the source's id where it has no
// such region), StorageName the source's name of the storage type (empty when
// the source has no storage table): both differ from the ids at GCP.
type StoragePrice struct {
	Vendor      string
	RegionID    string
	StorageID   string
	StorageName string
	Unit        string
	USD         float64
}

// IPv4Price is a row of the source's public IPv4 price table: the USD price
// of an address per Unit ("hour" or "month"). RegionID is the vendor's name of
// the region, as in StoragePrice.
type IPv4Price struct {
	Vendor   string
	RegionID string
	Unit     string
	USD      float64
}

// Data is one consistent state of the source: what a refresh reads.
type Data struct {
	// Version identifies the data (Keeper's database hash); a refresh that
	// reads the same version produces the same catalog.
	Version   string
	FetchedAt time.Time
	// SnapshotRead says that the data was read from Keeper's snapshot files
	// (not from a development driver's static catalog).
	SnapshotRead bool
	// AuxPricesRead says that StoragePrices and IPv4Prices are the source's
	// own rows (Keeper's snapshot), which the drivers that price disks and
	// addresses take from the catalog; false for a development driver's static
	// catalog, which has none.
	AuxPricesRead bool
	// PublishedAt is when the source published that version (Keeper's
	// SC-Data-Published-At); zero when the source does not say.
	PublishedAt time.Time
	// SnapshotVersion is Keeper's data version within data that a MuxSource
	// merged from several sources (whose Version is then a digest of the
	// parts'); empty when Version is Keeper's own or no part read Keeper.
	SnapshotVersion string

	Servers []Server
	Regions []Region
	Zones   []Zone
	Prices  []Price
	// Vendors is the vendor table; empty when the source has none or could not
	// read it (billing retention then reports NoKeeperData, nothing else
	// depends on it).
	Vendors []Vendor
	// StoragePrices and IPv4Prices are the vendors' price rows of the source
	// for the drivers that price an offering's disks and public address (active,
	// USD, above zero); they are not selected by scope.
	StoragePrices []StoragePrice
	IPv4Prices    []IPv4Price

	// Scores holds the benchmark scores the request asked for, by the request's
	// metric query ID, then by APIReference of that query's vendor. Types
	// without a score are absent.
	Scores map[string]map[string]float64
	// Selected holds the members of the selection profiles the request asked
	// for, by the request's selection query ID, then by APIReference.
	Selected map[string]map[string]Member
	// Invalid maps the ID of a metric or selection query the source could not
	// answer for a reason of the query itself (an unknown benchmark config, an
	// invalid selector) to the reason. Those labels are DoesNotExist; the rest
	// of the refresh is not affected.
	Invalid map[string]string
}

// Member is a type that belongs to a selection profile.
type Member struct {
	// Score is the (normalised) ranking score, nil without a ranking or a score.
	Score *float64
}
