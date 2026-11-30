/*
This Source Code Form is subject to the terms of the Mozilla Public
License, v. 2.0. If a copy of the MPL was not distributed with this
file, You can obtain one at https://mozilla.org/MPL/2.0/.
*/

package v1alpha1

import (
	"github.com/SpareCores/scarpenter/pkg/apis/v1alpha1/alicloud"
	"github.com/SpareCores/scarpenter/pkg/apis/v1alpha1/aws"
	"github.com/SpareCores/scarpenter/pkg/apis/v1alpha1/azure"
	"github.com/SpareCores/scarpenter/pkg/apis/v1alpha1/fake"
	"github.com/SpareCores/scarpenter/pkg/apis/v1alpha1/gcp"
	"github.com/SpareCores/scarpenter/pkg/apis/v1alpha1/hcloud"
	"github.com/SpareCores/scarpenter/pkg/apis/v1alpha1/oci"
	"github.com/SpareCores/scarpenter/pkg/apis/v1alpha1/ovh"
	"github.com/SpareCores/scarpenter/pkg/apis/v1alpha1/qemu"
	"github.com/SpareCores/scarpenter/pkg/apis/v1alpha1/upcloud"
	"github.com/SpareCores/scarpenter/pkg/apis/v1alpha1/vultr"
)

// This file is the only place of the shared API that names vendors. The
// structs here have one typed field per vendor, because controller-gen
// generates one schema per vendor key (ADR-014, ADR-020); a vendor's driver
// plan adds its package under this directory and one line to each of
// VendorBlocks, StorageProfile, NetworkProfile and PlacementProfile (and to
// Names, Get and the For methods). Nothing else in the shared types changes.

// VendorBlocks has one block per vendor (spec.vendors). A vendor is enabled
// for the SCNodeClass by having a block; an empty block ({}) means "all
// defaults".
// +kubebuilder:validation:MinProperties=1
type VendorBlocks struct {
	// alicloud configures Alibaba Cloud (ECS) nodes.
	// +optional
	Alicloud *alicloud.Settings `json:"alicloud,omitempty"`

	// aws configures AWS nodes.
	// +optional
	AWS *aws.Settings `json:"aws,omitempty"`

	// azure configures Azure nodes.
	// +optional
	Azure *azure.Settings `json:"azure,omitempty"`

	// fake configures the fake (KWOK) development vendor.
	// +optional
	Fake *fake.Settings `json:"fake,omitempty"`

	// gcp configures GCP (Compute Engine) nodes.
	// +optional
	GCP *gcp.Settings `json:"gcp,omitempty"`

	// hcloud configures Hetzner Cloud nodes.
	// +optional
	HCloud *hcloud.Settings `json:"hcloud,omitempty"`

	// oci configures Oracle Cloud Infrastructure nodes.
	// +optional
	OCI *oci.Settings `json:"oci,omitempty"`

	// ovh configures OVHcloud Public Cloud nodes.
	// +optional
	OVH *ovh.Settings `json:"ovh,omitempty"`

	// qemu configures the qemu development vendor.
	// +optional
	QEMU *qemu.Settings `json:"qemu,omitempty"`

	// upcloud configures UpCloud nodes.
	// +optional
	UpCloud *upcloud.Settings `json:"upcloud,omitempty"`

	// vultr configures Vultr nodes.
	// +optional
	Vultr *vultr.Settings `json:"vultr,omitempty"`
}

// Vendor names, as they appear as keys of the vendor and profile blocks and in
// the scarpenter.sparecores.com/vendor label.
const (
	VendorAlicloud = "alicloud"
	VendorAWS      = "aws"
	VendorAzure    = "azure"
	VendorFake     = "fake"
	VendorGCP      = "gcp"
	VendorHCloud   = "hcloud"
	VendorOVH      = "ovh"
	VendorQEMU     = "qemu"
	VendorUpCloud  = "upcloud"
)

// VendorVultr is the name of the Vultr vendor block.
const VendorVultr = "vultr"

// VendorOCI is the name of the OCI vendor block.
const VendorOCI = "oci"

// Names returns the vendors that have a block, in a fixed order.
func (v VendorBlocks) Names() []string {
	var names []string
	if v.Alicloud != nil {
		names = append(names, VendorAlicloud)
	}
	if v.AWS != nil {
		names = append(names, VendorAWS)
	}
	if v.Azure != nil {
		names = append(names, VendorAzure)
	}
	if v.Fake != nil {
		names = append(names, VendorFake)
	}
	if v.GCP != nil {
		names = append(names, VendorGCP)
	}
	if v.HCloud != nil {
		names = append(names, VendorHCloud)
	}
	if v.OCI != nil {
		names = append(names, VendorOCI)
	}
	if v.OVH != nil {
		names = append(names, VendorOVH)
	}
	if v.QEMU != nil {
		names = append(names, VendorQEMU)
	}
	if v.UpCloud != nil {
		names = append(names, VendorUpCloud)
	}
	if v.Vultr != nil {
		names = append(names, VendorVultr)
	}
	return names
}

// StorageProfile is a named storage setup, in the vendor's own terms, for each
// vendor it applies to. On a vendor without a block the profile does not exist.
// +kubebuilder:validation:MinProperties=1
type StorageProfile struct {
	// +optional
	Alicloud *alicloud.Storage `json:"alicloud,omitempty"`
	// +optional
	AWS *aws.Storage `json:"aws,omitempty"`
	// +optional
	Azure *azure.Storage `json:"azure,omitempty"`
	// +optional
	Fake *fake.Storage `json:"fake,omitempty"`
	// +optional
	GCP *gcp.Storage `json:"gcp,omitempty"`
	// +optional
	HCloud *hcloud.Storage `json:"hcloud,omitempty"`
	// +optional
	OVH *ovh.Storage `json:"ovh,omitempty"`
	// +optional
	QEMU *qemu.Storage `json:"qemu,omitempty"`
	// +optional
	UpCloud *upcloud.Storage `json:"upcloud,omitempty"`
	// +optional
	Vultr *vultr.Storage `json:"vultr,omitempty"`
}

// NetworkProfile is a named network setup (NIC features) per vendor.
// +kubebuilder:validation:MinProperties=1
type NetworkProfile struct {
	// +optional
	Alicloud *alicloud.Network `json:"alicloud,omitempty"`
	// +optional
	AWS *aws.Network `json:"aws,omitempty"`
	// +optional
	Azure *azure.Network `json:"azure,omitempty"`
	// +optional
	Fake *fake.Network `json:"fake,omitempty"`
	// +optional
	GCP *gcp.Network `json:"gcp,omitempty"`
	// +optional
	QEMU *qemu.Network `json:"qemu,omitempty"`
	// +optional
	Vultr *vultr.Network `json:"vultr,omitempty"`
}

// PlacementProfile is a named placement and tenancy setup per vendor.
// +kubebuilder:validation:MinProperties=1
type PlacementProfile struct {
	// +optional
	Alicloud *alicloud.Placement `json:"alicloud,omitempty"`
	// +optional
	AWS *aws.Placement `json:"aws,omitempty"`
	// +optional
	Azure *azure.Placement `json:"azure,omitempty"`
	// +optional
	Fake *fake.Placement `json:"fake,omitempty"`
	// +optional
	GCP *gcp.Placement `json:"gcp,omitempty"`
	// +optional
	HCloud *hcloud.Placement `json:"hcloud,omitempty"`
	// +optional
	OVH *ovh.Placement `json:"ovh,omitempty"`
	// +optional
	QEMU *qemu.Placement `json:"qemu,omitempty"`
	// +optional
	UpCloud *upcloud.Placement `json:"upcloud,omitempty"`
	// +optional
	Vultr *vultr.Placement `json:"vultr,omitempty"`
}

// The accessors below give the rest of the code generic access to a vendor's
// block by name, so nothing outside this file switches on vendor names.

// Get returns the vendor's block (a pointer to the vendor package's Settings)
// and whether the vendor has one.
func (v VendorBlocks) Get(vendor string) (any, bool) {
	switch vendor {
	case VendorAlicloud:
		return orNil(v.Alicloud), v.Alicloud != nil
	case VendorAWS:
		return orNil(v.AWS), v.AWS != nil
	case VendorAzure:
		return orNil(v.Azure), v.Azure != nil
	case VendorFake:
		return orNil(v.Fake), v.Fake != nil
	case VendorGCP:
		return orNil(v.GCP), v.GCP != nil
	case VendorHCloud:
		return orNil(v.HCloud), v.HCloud != nil
	case VendorOCI:
		return orNil(v.OCI), v.OCI != nil
	case VendorOVH:
		return orNil(v.OVH), v.OVH != nil
	case VendorQEMU:
		return orNil(v.QEMU), v.QEMU != nil
	case VendorUpCloud:
		return orNil(v.UpCloud), v.UpCloud != nil
	case VendorVultr:
		return orNil(v.Vultr), v.Vultr != nil
	}
	return nil, false
}

// For returns the vendor's block of the profile (a pointer to the vendor
// package's storage type) and whether the profile has one.
func (p StorageProfile) For(vendor string) (any, bool) {
	switch vendor {
	case VendorAlicloud:
		return orNil(p.Alicloud), p.Alicloud != nil
	case VendorAWS:
		return orNil(p.AWS), p.AWS != nil
	case VendorAzure:
		return orNil(p.Azure), p.Azure != nil
	case VendorFake:
		return orNil(p.Fake), p.Fake != nil
	case VendorGCP:
		return orNil(p.GCP), p.GCP != nil
	case VendorHCloud:
		return orNil(p.HCloud), p.HCloud != nil
	case VendorOVH:
		return orNil(p.OVH), p.OVH != nil
	case VendorQEMU:
		return orNil(p.QEMU), p.QEMU != nil
	case VendorUpCloud:
		return orNil(p.UpCloud), p.UpCloud != nil
	case VendorVultr:
		return orNil(p.Vultr), p.Vultr != nil
	}
	return nil, false
}

// For returns the vendor's block of the profile and whether it has one.
func (p NetworkProfile) For(vendor string) (any, bool) {
	switch vendor {
	case VendorAlicloud:
		return orNil(p.Alicloud), p.Alicloud != nil
	case VendorAWS:
		return orNil(p.AWS), p.AWS != nil
	case VendorAzure:
		return orNil(p.Azure), p.Azure != nil
	case VendorFake:
		return orNil(p.Fake), p.Fake != nil
	case VendorGCP:
		return orNil(p.GCP), p.GCP != nil
	case VendorQEMU:
		return orNil(p.QEMU), p.QEMU != nil
	case VendorVultr:
		return orNil(p.Vultr), p.Vultr != nil
	}
	return nil, false
}

// For returns the vendor's block of the profile and whether it has one.
func (p PlacementProfile) For(vendor string) (any, bool) {
	switch vendor {
	case VendorAlicloud:
		return orNil(p.Alicloud), p.Alicloud != nil
	case VendorAWS:
		return orNil(p.AWS), p.AWS != nil
	case VendorAzure:
		return orNil(p.Azure), p.Azure != nil
	case VendorFake:
		return orNil(p.Fake), p.Fake != nil
	case VendorGCP:
		return orNil(p.GCP), p.GCP != nil
	case VendorHCloud:
		return orNil(p.HCloud), p.HCloud != nil
	case VendorOVH:
		return orNil(p.OVH), p.OVH != nil
	case VendorQEMU:
		return orNil(p.QEMU), p.QEMU != nil
	case VendorUpCloud:
		return orNil(p.UpCloud), p.UpCloud != nil
	case VendorVultr:
		return orNil(p.Vultr), p.Vultr != nil
	}
	return nil, false
}

// orNil returns the pointer as an any, or a plain nil when it is nil, so that
// callers can compare the result with nil.
func orNil[T any](p *T) any {
	if p == nil {
		return nil
	}
	return p
}

// RegionLister is implemented by the vendor blocks (spec.vendors.<vendor>): the
// allow-list of regions, empty meaning every region the vendor has.
// +kubebuilder:object:generate=false
type RegionLister interface {
	GetRegions() []string
}

// RegionSetter is implemented by the vendor blocks that have a region allow-list.
// +kubebuilder:object:generate=false
type RegionSetter interface {
	SetRegions(regions []string)
}

// ImageOwnerGetter is implemented by the vendor blocks that name the account that
// owns the boot images (AWS imageOwner); empty means the vendor's official owner.
// The owner is asked for one architecture ("amd64" or "arm64"); a vendor with one
// owner for both ignores it.
// +kubebuilder:object:generate=false
type ImageOwnerGetter interface {
	GetImageOwner(arch string) string
}

// ImageOwner returns the image owner the vendor's block names for the
// architecture ("" for the vendor's official one).
func (v VendorBlocks) ImageOwner(vendor, arch string) string {
	if block, ok := v.Get(vendor); ok {
		if g, ok := block.(ImageOwnerGetter); ok {
			return g.GetImageOwner(arch)
		}
	}
	return ""
}

// Regions returns the region allow-list of the vendor's block (empty: every
// region), and whether the vendor has a block.
func (v VendorBlocks) Regions(vendor string) ([]string, bool) {
	block, ok := v.Get(vendor)
	if !ok {
		return nil, false
	}
	if l, ok := block.(RegionLister); ok {
		return l.GetRegions(), true
	}
	return nil, true
}

// SetRegions replaces the region allow-list of the vendor's block.
func (v VendorBlocks) SetRegions(vendor string, regions []string) {
	if block, ok := v.Get(vendor); ok {
		if r, ok := block.(RegionSetter); ok {
			r.SetRegions(regions)
		}
	}
}
