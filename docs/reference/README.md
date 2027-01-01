# Reference

Technical descriptions of how each part of SCarpenter works.

## API and controller

- [`SCNodeClass` API](api.md) — every field, generated from the CRD
  ([JSON Schema](schema/scnodeclass.schema.json), [examples](../examples)).
- [Controller](controller.md) — flags, environment variables, Helm values, status
  conditions, quotas, metrics, Events and permissions.
- [Labels and annotations](labels.md) — the names SCarpenter owns.
- [Labels and offerings](labels-and-offerings.md) — how the Spare Cores catalog becomes
  instance types, labels and priced offerings.

## Nodes and vendor resources

- [Node settings](node-settings.md) — disks, network and placement: the defaults, the
  overrides, profiles and drift.
- [Node bootstrap](node-bootstrap.md) — how a Flatcar node is configured and joins the
  cluster, and the security of the join.
- [Vendor resources](vendor-resources.md) — the networks, firewalls and placement groups
  SCarpenter uses or creates, and when it deletes them.
- [Resource selectors](resource-selectors.md) — the `use` selector that finds your own
  resources, per vendor and kind.
- [Infrastructure hand-off](infrastructure-handoff.md) — what you provide per vendor, and
  what SCarpenter does without it.
- [Image copies](image-copies.md) — the settings, status, metrics and Events of the
  on-demand copies of the boot image.

## Drivers

Regions, images, launch, node settings, resources, quotas, errors and permissions of each
vendor, and what is not verified live yet.

- [AWS driver](aws-driver.md) ([IAM policy](aws-iam-policy.json))
- [OCI driver](oci-driver.md) ([IAM policy](oci-iam-policy.txt))
- [OVHcloud driver](ovh-driver.md) ([IAM policy](ovh-iam-policy.json))
- [GCP driver](gcp-driver.md) ([role](gcp-iam-role.yaml),
  [role with managed networks](gcp-iam-role-managed.yaml))
- [Azure driver](azure-driver.md) ([role](azure-role.json))
- [Alibaba Cloud driver](alicloud-driver.md) ([RAM policy](alicloud-ram-policy.json))
- [Hetzner Cloud driver](hcloud-driver.md)
- [UpCloud driver](upcloud-driver.md)
- [Vultr driver](vultr-driver.md)

## For contributors

- [Driver contract](driver-contract.md) — the `Driver` interface, capabilities, error
  classes, the conformance suite and the fake driver.
