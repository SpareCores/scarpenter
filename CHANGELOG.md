# Changelog

All notable user-visible changes to SCarpenter are listed here. Earlier releases are described on the [GitHub releases page](https://github.com/SpareCores/scarpenter/releases).

## Unreleased

- Docs: outdated statements corrected (AWS spot interruptions and bare metal, UpCloud template tiers, GCP arm64 images, the status of the e2e lanes), and the index pages list the user pages first.

## 1.1.0 - 2027-01-02

- UpCloud: node root disks are deleted with their node again. A disk inherits its template's `scarpenter-use` label, which made SCarpenter keep it, so every removed node left a billed disk behind. After the upgrade, the garbage collector deletes the leftover disks of this cluster (unattached, with their NodeClaim gone) in the zones in use; check other zones by hand. `scarpenter-use` no longer protects a disk that carries SCarpenter's node labels: remove those labels from a disk you want to keep.
- UpCloud: a plan that boots from MaxIOPS in a zone that only has a standard template now fails with `TierMismatch` instead of falling back to standard.
- The boot volume type of AWS, GCP, Azure, Alibaba Cloud, UpCloud, OCI and OVH (`bootFromVolume`) now comes from Keeper's `bootable_storage_ids` instead of static tables. A type is offered only with a boot volume type Keeper lists for it; a pinned one that is not listed makes the type unavailable (reason in the drop detail, `Unsupported` at launch), and a type with no bootable data is dropped as `NotLaunchable`. GCP never uses `hyperdisk-balanced-high-availability`. UpCloud accepts `hdd` as a root tier and defaults to the plan's included tier when bootable.
- Alibaba: ESSD disk prices were missing from the cost ranking because Keeper's `cloud_essd-plN` price ids were not recognised, so ESSD root and data disks made an offering's price incomplete (ranked without the disk cost, or dropped when incomplete prices are not allowed). They are now read.
- New label `scarpenter.sparecores.com/hypervisor` (`bare-metal`, `nitro`, `xen`, `kvm`, `hyper-v`), Keeper's hypervisor of the type, so NodePools can select on it. The requirement is not defined (`DoesNotExist`) on types for which Keeper has no (or an unknown) hypervisor.
- AWS: bare metal types (`*.metal`, by Keeper's hypervisor) are launched only while Karpenter's `--registration-timeout` is at least 25 minutes, like OCI and Vultr bare metal; while it is shorter they are dropped as `NotLaunchable`. They stay allowed on spot.
- OCI: bare metal is decided by Keeper's hypervisor instead of the `BM.` name prefix (the 25 minute registration window, no spot, no arm64 launch options).
- Vultr: the dedicated GPU plans are recognised by Keeper's family "Dedicated Metal GPU" instead of Vultr's live plan list (`type` `vdm`); the other `vcg` plans stay `NotLaunchable`. The launch no longer reads the plan list for the plan type.

## 1.0.1 - 2026-12-02

- Azure: a region in which the subscription can launch no size (`NoLaunchableSize`, a region restricted for the subscription) is dropped from the catalog like an unreadable region, and is no longer a quota refresh failure: `scarpenter_quota_refresh_errors_total` is not incremented and nothing is logged at error level (the change is logged once at info). Other errors in the region are still counted and logged.

## 1.0.0 - 2026-12-02

- A failed quota or launchable-types refresh is now logged (error level, with the vendor, region, kind of refresh and the vendor's error), so the `scarpenter_quota_refresh_errors_total` alert can be traced in the logs. A repeated identical error is logged at most every 15 minutes, a changed error at once, and the recovery once at info.

## 0.7.26 - 2026-12-01

- AWS: a type that EC2 reports without IPv6 support (m3 and some other old generations) is no longer offered to a NodeClass with `publicIPv6: true` (dropped as `NotLaunchable`). A launch of one, and EC2's `UnsupportedOperation: IPv6 addresses are not supported on <type>`, is an `InvalidOffering` for that NodeClass alone, and the refusal teaches the driver's type table so the next catalog build drops the type.
- AWS: the `RunInstances` `ClientToken` is derived from the NodeClaim and the whole request (without user-data), so retries in another zone, type or capacity type no longer fail with `IdempotentParameterMismatch`. The NodeClaim's instance is looked up by its cluster and NodeClaim tags before each launch; a mismatch that still happens looks it up again, then retries once with a salted token, and is `Retryable` if it persists (no offering is marked).
- Alibaba Cloud: the lookup of the NodeClaim's instance before a launch also filters on the cluster tag.

## 0.7.25 - 2026-12-01

- GCE: `vendors.gcp.imageProjects` with only one architecture set (for example `{arm64: my-images}`) no longer fails validation of the whole vendor; an empty or absent architecture falls back to `imageProject`, then the default.
- hcloud: a Flatcar snapshot now has one size per architecture in every location: the smallest disk among the types sold in any location, independent of stock and of the lookup region. Before, a snapshot built in a location whose smallest type has a bigger disk (for example ash, 40 GB, against the EU's 20 GB) was rejected in the other regions of the NodeClass and stayed `ImageBuilding` ("the snapshot N is available"). A snapshot left over from an earlier size no longer causes `ImageAmbiguous` (the one labelled with the current size wins), and a region keeps using an older, bigger snapshot that fits all its types until the right-sized one is built. The build server runs where such a type is in stock, else where it is only sold, so arm64 builds no longer fail with "no arm server type is launchable in any location" when the API reports the arm types out of stock.

## 0.7.24 - 2026-11-30

- Offerings of an architecture that has no image and cannot get one (GCE arm64 without an image source, hcloud with building off, AWS with image copies off, no `imageOwner` and no images selector) are now unavailable with the reason `NoImage`, instead of being offered and failing at launch. GCE now reports an explicit arm64 `NoImage` entry in the image status; `ImagesReady` ignores it.

## 0.7.23 - 2026-11-30

- GCE: add `vendors.gcp.imageProjects`, an image project per architecture (`amd64`, `arm64`). An entry wins over `imageProject` for its architecture; an architecture without one keeps `imageProject`, else the default.
- hcloud: build each Flatcar snapshot in a location where a server type of its architecture can be launched, so arm64 images are built for NodeClasses whose first region (for example `ash`) has no arm types.

## 0.7.22 - 2026-11-30

- Docs: explain why AWS g5g (GPU architecture) and g6f/gr6f (fractional GPUs) are not offered ([#146](https://github.com/SpareCores/scarpenter/pull/146)).
- Add Flatcar beta 4865.1.0 with NVIDIA 580 driver pins, so AWS g7 and g7e are offered on NodeClasses that use that release; the default and CI Flatcar stay on stable 4757.2.3 ([#147](https://github.com/SpareCores/scarpenter/pull/147)).
