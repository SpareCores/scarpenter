# Changelog

All notable user-visible changes to SCarpenter are listed here. Earlier releases are described on the [GitHub releases page](https://github.com/SpareCores/scarpenter/releases).

## Unreleased

- AWS: a type that EC2 reports without IPv6 support (m3 and some other old generations) is no longer offered to a NodeClass with `publicIPv6: true` (dropped as `NotLaunchable`), and `UnsupportedOperation: IPv6 addresses are not supported on <type>` now rejects the type in every zone and for both capacity types, instead of one zone at a time.
- AWS: the `RunInstances` `ClientToken` is derived from the NodeClaim and the zone, type, capacity type, image, subnet, security groups, placement group and IPv6 setting, so retries in another zone, type or capacity type no longer fail with `IdempotentParameterMismatch`. The NodeClaim's instance is looked up by its tag before each launch, and a mismatch that still happens is an `InvalidOffering`, not `Fatal`.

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
