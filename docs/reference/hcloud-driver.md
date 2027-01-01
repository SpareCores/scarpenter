# Hetzner Cloud driver

The `hcloud` driver (`pkg/vendors/hcloud`, vendor ID and registration name `hcloud`):
servers through `POST /servers` from Flatcar snapshots of the user's own project, the
project's locations as regions and zones, vendor-native node settings (data volumes,
spread placement groups), managed and brought resources (firewalls, placement groups,
volumes, private networks) and an optional server limit for headroom-aware placement.
Design: plan 15, overview section 11, ADR-020 to ADR-024. The contract it implements is
the [driver contract](driver-contract.md); the settings it reads are in
[node settings](node-settings.md); the resource engine around it is in
[vendor resources](vendor-resources.md); the selector is in
[resource selectors](resource-selectors.md#hcloud). How to make the images:
[Set up Hetzner Cloud](../how-to-guides/set-up-hcloud.md#1-the-flatcar-image).

It is enabled with `--vendors=hcloud` (the chart: `vendors.hcloud.enabled`). Tests run
against the in-memory API of `pkg/vendors/hcloud/fake` and the shared conformance suite;
nothing in the repository's tests calls Hetzner (the first live run is the L5 lane).

## Table of Contents

- [Capabilities](#capabilities)
- [What is different on Hetzner](#what-is-different-on-hetzner)
- [Credentials and the client](#credentials-and-the-client)
- [Regions and zones](#regions-and-zones)
- [Images](#images)
- [Launch](#launch)
- [Node settings](#node-settings)
- [Resources and network](#resources-and-network)
- [What your IaC provides](#what-your-iac-provides)
- [Labels and names](#labels-and-names)
- [States, references and provider IDs](#states-references-and-provider-ids)
- [Quotas and availability](#quotas-and-availability)
- [Billing](#billing)
- [Error mapping](#error-mapping)
- [In-memory fake](#in-memory-fake)
- [Deferred](#deferred)
- [What is not verified against Hetzner yet](#what-is-not-verified-against-hetzner-yet)

## Capabilities

| Interface | Hetzner Cloud |
|---|---|
| `Driver` | regions (locations), zones (the location itself), `ResolveImage`, `CreateInstance`, `GetInstance`, `FindInstance`, `ListInstances`, `DeleteInstance`, `TagKey` |
| `NodeClassValidator` | syntax of the `hcloud` block and of the hcloud blocks of the profiles, the isolation rule for a brought network |
| `ImageReporter` | `status.vendors.hcloud.images`, condition `ImagesReady`: one snapshot per architecture, reported for every location of the NodeClass; a missing one is built ([building](#building-the-snapshot)) |
| `NodeOptions`, `EpochReporter` | defaults, `RootDiskForType`, `Supported`, `PriceDelta`, `Prepare` with device hints; the epoch changes when the server type table or the volume prices load |
| `ManagedResources` | kinds `volumes`, `placementGroups`, `firewalls`, `networks` (use only) and the `images` selector |
| `QuotaReporter`, `OfferingLister` | one global bucket `servers` when `--hcloud-server-limit` is set; launchable types by location from `GET /server_types` |
| `BillingDescriber` | hourly, per started hour, a stopped server still bills: **unverified**, so [billing retention](controller.md#billing-retention) stays off until the live check passed. `Instance.BillingStart` is the server's `created`. |
| `ArchNamer` | `{vendorArch}` is `x86` or `arm` |

## What is different on Hetzner

- **No public Flatcar image.** Snapshots in your own project, found by labels, global in
  the project, per architecture, not per location. The driver builds a missing one itself
  (rung 4, ADR-030), [below](#building-the-snapshot).
- **No spot, no instance profiles, no IAM.** Every server is on-demand (a spot request is `Unsupported`, code `NoSpot`, before any call); the token is the
  whole credential and it is bound to one project.
- **The root disk belongs to the server type** (20 to 960 GB): the scheduler's ephemeral
  storage is per type and a profile cannot change it.
- **Billing is hourly**, rounded up per started hour, and a Primary IPv4 and volumes bill
  separately.
- **A server is open without a firewall**, and firewalls filter only the public interface.
- **The project's limits cannot be read** through the API.

## Credentials and the client

One credential, one project: `HCLOUD_TOKEN` (the chart: `vendors.hcloud.credentials.secret.existingSecret`)
is a read-write token of the project, created in the Console, separate from your IaC's
own so that it can be rotated apart. It gives full control of the project: use a project
that holds only SCarpenter's workload, because label filtering (the driver deletes only
what carries its ownership marker) is the only scoping SCarpenter does. `HCLOUD_ENDPOINT`
overrides the API URL (tests). Several projects in one controller are not supported.

`Init` builds the client and makes no call. One client serves the whole project (no
per-region clients). Every call runs under its own deadline: 30 seconds (90 for the wait of
the create action); a call that runs into it fails `Retryable` with code `CallTimeout`.
The SDK retries `rate_limit_exceeded`, `conflict`, `bad_gateway` and `timeout` itself. The
user agent is `scarpenter/<version>` and the SDK's request metrics go to the controller's
metrics registry.

**Rate limit.** Hetzner allows 3600 requests an hour per project, refilled one per second.
The driver never makes a per-node `GET` in a loop: the server list is one project-wide
paginated call shared for 5 seconds, the server types are read every 3 minutes, and
resources are listed once per kind. The headers of every response feed the gauges
`scarpenter_hcloud_api_remaining` and `scarpenter_hcloud_api_limit`; below 20 % remaining the
driver logs a warning (at most every 5 minutes).

## Regions and zones

`Regions` is `GET /locations` (cached for an hour): `fsn1`, `nbg1`, `hel1`, `ash`, `hil`,
`sin`. A location is its own zone (`topology.kubernetes.io/zone` and
`scarpenter.sparecores.com/zone-id` both carry it). `spec.vendors.hcloud.regions` narrows
them; empty means every location of the project. A location belongs to a network zone
(`eu-central`: fsn1, nbg1, hel1; `us-east`: ash; `us-west`: hil; `ap-southeast`: sin), which
matters for private networks.

## Images

Rung 4 of ADR-021 (ADR-030): the Flatcar snapshot of the pinned release in your own project, one per
architecture, found by its labels:

| Label | Value |
|---|---|
| `os` | `flatcar` |
| `flatcar-channel` | the channel (`stable`) |
| `flatcar-version` | the pinned version (for example `4757.2.3`) |

plus the snapshot's architecture (`x86`, `arm`). `GET /images?type=snapshot&status=available&
architecture=...&label_selector=...` is narrowed to one snapshot (below); none is `ImageNotFound`
(NotFound: the region's images are not ready). Snapshots the driver cannot tell apart are `ImageAmbiguous`
(Fatal: the driver never guesses): several that fit every type and are not labelled with a size by SCarpenter,
or several labelled with the current size. Leftovers of other sizes never make a lookup ambiguous. When no size is known (no type of the architecture is
sold, or the API lists no locations) the lookup keeps the plain rule: exactly one snapshot. `resources.images.use` replaces the lookup with the shared selector
(`ids` under the key `*` since snapshots are global, `tags` and `expression` as labels,
`match.architecture`, `state`, `includeDeprecated`, `createdAfter`/`createdBefore`, `description`;
`filters` `type`, `status`, `bound_to`; `name` matches system images only, snapshots have none).
Whatever the lookup, the image's `flatcar-channel` and `flatcar-version` labels must say the
pinned release or it is never booted (`ImageVersionMismatch`, `ImageVersionUnknown`). Answers are
cached for an hour, a missing image for five minutes.

### Building the snapshot

When the label lookup finds no snapshot for an architecture, the driver builds it (ADR-030), the way
[`hcloud-upload-image`](https://github.com/apricote/hcloud-upload-image) does and with its library:

1. A temporary server, with a temporary SSH key, boots the rescue system. Snapshots are project-global, so it is
   built once per release and architecture, and has one size in every location: the **smallest disk** among the
   architecture's types that are sold (listed in `locations` and not past `deprecation.unavailable_after`) in any
   location of the project, read from the live server type list (no pinned name). Stock does not change it. The
   build server is a type with exactly that disk, in the first location of the NodeClass, else of the project,
   where one is in stock (Hetzner sells arm types and the smallest x86 types only in some locations). A location
   that sells it but reports it out of stock (`available: false`, an indicator, not a guarantee) is used only when
   no location has one in stock. After a failed build, the failed location is used again only when no other
   location qualifies at the same level (in stock, or only sold). When no location sells one, the build does
   not start and the image says `ImageBuildFailed` with "no <arch> server type is launchable in any location".
   The snapshot carries the label `scarpenter.sparecores.com/image-disk=<GB>`. A snapshot whose disk is bigger
   than that size is not used while a snapshot of that size is missing, and is not preferred once one exists: of
   the snapshots that fit, the one labelled with the current size wins, else the newest of SCarpenter's. While the
   right-sized snapshot is missing, building or failed, a region keeps using the snapshot with the smallest
   disk that still fits every type sold in that region (so a launch never meets `ImageDiskTooBig`); the
   right-sized one is built only when some region of a NodeClass has no usable snapshot, and wins once it exists.
2. The controller connects over SSH to its public IPv4 and has it download
   `https://<channel>.release.flatcar-linux.net/<arch>-usr/<version>/flatcar_production_hetzner_image.bin.bz2`
   and write it to the disk.
3. The server is snapshotted with the labels `os=flatcar`, `flatcar-channel`, `flatcar-version`, the description
   `Flatcar <channel> <version> <arch>`, and is deleted with its key.

| | |
|---|---|
| When | a NodeClass without `resources.images.use` pins a release that has no snapshot for an architecture, and `--hcloud-build-images` is on (the default) |
| Who | the leader (the image report of the NodeClass controller) |
| How many | one build at a time per controller, amd64 first; a snapshot of the release in any status, or another cluster's build server for the release, is waited for |
| Labels | the server, its SSH key and the snapshot carry `scarpenter.sparecores.com/image-build=<cluster>` (and `apricote.de/created-by=hcloud-upload-image`) |
| Leftovers | the first build of a controller process and every failed build first delete this cluster's servers and keys with that label |
| Timeout | 30 minutes per build; a failed build is retried after 15 minutes |
| Status | the architecture's image says `ImageBuilding` (or `ImageBuildFailed` with the error); so does `ImagesReady` where the region's images block; Events `ImageBuilding` (Normal) and `ImageBuildFailed` (Warning) on the NodeClass, once per architecture and outcome |
| Cost | one started hour of a small server and the snapshot's storage |
| Network | the controller needs outbound TCP 22 to the temporary server; the server needs HTTPS to Flatcar's release server |

The image is checked by HTTPS only, as with `hcloud-upload-image`. To make the snapshots yourself instead:
[the how-to](../how-to-guides/set-up-hcloud.md#1-the-flatcar-image) and `--hcloud-build-images=false`. With building off, an architecture of a NodeClass without `resources.images.use` that
has no snapshot is reported with the reason `NoImage`: the offerings of its types are unavailable (reason `NoImage`)
until the snapshot exists, and the entry does not make `ImagesReady` false.

## Launch

`CreateInstance` turns a resolved `LaunchSpec` into the one `POST /servers`:

| Field | Value |
|---|---|
| `name` | the NodeClaim name; longer than 63 characters or not an RFC 1123 label: the first 50 characters, `-`, an 8-character hash |
| `server_type`, `location` | the API reference (`cpx22`) and the location name |
| `image` | the resolved snapshot ID |
| `user_data` | the rendered Ignition, at most 32 KiB |
| `labels` | the logical tags, the NodeClass's own tags, `scarpenter.sparecores.com/idempotency-key` (the NodeClaim UID), `scarpenter.sparecores.com/capacity-type` (`on-demand`) |
| `public_net` | `enable_ipv4`, `enable_ipv6` (at least one is required) |
| `networks`, `firewalls`, `placement_group`, `ssh_keys` | the resolved IDs, only when set |
| `volumes`, `automount` | the pre-created volumes, `automount: false` |
| `start_after_create` | true |

Volumes are created with `BuildVolumeOpts` (10 to 10240 GB, no format: the first-boot
unit formats them); their device is `/dev/disk/by-id/scsi-0HC_Volume_<id>`.
`FirewallRules` makes inbound-only rules, one per rule and protocol (`any` becomes
tcp, udp and icmp, ports only on tcp and udp; a tcp or udp rule without ports
gets `1-65535`, since the API requires a port for both); no rules mean a
deny-all-inbound firewall.

`Project.Create` waits for the create action (a failed or timed-out action deletes
the half-created server, waits for that delete so the name and the key are free, and
returns the classified error). **Idempotency**: Hetzner
has no create token; the server name is unique per project. A replay fails with
`uniqueness_error`, the server is read by name and returned when its
`idempotency-key` label is the key, whatever zone and type the replay asked for. A
server of that name with another key, or one in status `deleting`, is `Retryable`
code `NameInUse`. The instance
returned by a create is `pending` (read before the start action); `Get` reports it
running afterwards.


## Node settings

Built-in defaults (layer 1): **nothing to set**. The root disk is the server type's, public
IPv4 is on and IPv6 off, there is no network, a managed deny-inbound firewall is created and
there is no placement group. The `hcloud` block and the storage profiles override them.

| Block | Fields |
|---|---|
| `regions` | location allow-list |
| `networking` | the generic override: `publicIPv4` (default true), `publicIPv6` (default false), `inbound.rules`, `isolation` |
| `sshKey` | name or ID of a key of the project; default none (nodes are configured by Ignition) |
| `storage.data[]` | `name`, `size`, `filesystem`, `mountPath`; **no `root`, no `localStorage`** |
| placement profile | `placementGroup: {type: spread}` or `{use: {name}}`; there is no `cluster` placement and no tenancy |
| network profile | none: Hetzner has no NIC options |

**Data volumes.** Each `storage.data` entry is a volume created in the location before the server
(`POST /volumes` with `location`, no format), passed in `volumes` with `automount: false`; the
first-boot unit formats and mounts it by its stable `/dev/disk/by-id/scsi-0HC_Volume_<id>` link.
`size` is rounded up to whole GB (10 GB to 10 TB, at most 16 per server). Volumes outlive servers,
so the `volumes` kind is `perUse`: the engine deletes a volume no server uses after the grace period.

**Networking.** A server needs a public IPv4 or IPv6 address: private-only servers are refused
(they need a NAT route in your network to reach the sysext hosts, and the metadata service that
Ignition reads is not verified on them). IPv6-only is accepted only with a sysext mirror reachable over IPv6
(`--sysext-base-url`): `github.com` and its release hosts have no IPv6 address, so the NodeClass controller
refuses it without one.
`inbound.rules` become inbound rules of the firewall SCarpenter creates (`any` becomes one rule
per protocol of tcp, udp, icmp; at most 500); outbound is open.

**Placement.** A spread group holds at most 10 servers and a server is in one group. The driver
counts the members before a create and answers `InsufficientCapacity` with code `PlacementFull`
when the group is full (a second group per run key is not made).

**Validation** (`ValidateNodeClass`, shown in the NodeClass status): location names, the `sshKey`
form, volume sizes (10 to 10240 GB), duplicate names and mount paths, at most 16 volumes, inbound
CIDRs and protocols, the selector of every resource kind against the capability declaration
(`match` attributes, `filters` names, placeholders, `orderBy`), numeric IDs per location, label keys and
values of `tags`, `networks.create` (rejected), no public address (rejected), tag keys under
`scarpenter.sparecores.com/` (reserved). With a brought network (`resources.networks.use`) the
resolved `networking.isolation` (generic or the `hcloud` override) must be `nodeclass` or `none`: Hetzner
firewalls filter only the public interface, so nodes on a shared private network reach each other at every
level; `run` (the default) is not possible until SCarpenter creates per-run networks. Bring a network
dedicated to the NodeClass. A network found by the opt-in label is held to the same rule at the launch
(`Fatal`, `InvalidSettings`).

**Price delta** (`PriceDelta`): volumes at Keeper's `block` price of the location per GB-month over 730 hours
plus the Primary IPv4 at Keeper's `ipv4_price` row of the location (monthly rows over 730 hours; override with
`SCARPENTER_HCLOUD_IPV4_PRICE`, chart `vendors.hcloud.ipv4Price`, which also covers a location without a row). Both
prices come from the Keeper snapshot the catalog loaded.
Traffic over the included amount is not priced. The price is incomplete when a price is unknown.
A storage profile is supported in a location only when Keeper has a `block` row for it (after the first refresh).

## Resources and network

| Kind | Scope, default policy | `use` | Without `use` |
|---|---|---|---|
| `images` | global in the project | `ids` under `*`, `tags`, `expression`, `match`, `filters` | the label lookup above (not managed) |
| `networks` | region, `retain` | `ids` per location, `name`, `tags`, `expression`, `match.cidr`/`within`/`zone` (network zone) | a network with the opt-in label, else none: **not created in v1** (an optional kind), the server has public addresses only |
| `firewalls` | region, `idleTTL` 24 h | `ids`, `name`, `tags`, `expression` | an opt-in-tagged firewall, else one deny-inbound firewall per location with the `networking.inbound` rules, applied at server create by ID |
| `placementGroups` | run, `perUse` | `use: {name}` in a placement profile | one group per (location, profile, run key) |
| `volumes` | node, `perUse` | none (internal) | one per node and `storage.data` entry |

- A network is attached when `resources.networks.use` or the opt-in label `scarpenter.sparecores.com/use: "true"`
  provides one; nothing found is no network (the kind is optional to the core). `Resolve` keeps the networks
  that have a cloud subnet in the network zone of the location; a location where the selector finds none is
  gated with the reason. Your IaC needs no subnet ID: a server created with `networks: [<id>]` gets an address
  from the subnet of its location's network zone. A network holds at most 100 servers.
- The firewall is applied by ID in the create call, not by label selector: a label-selector firewall attaches
  with a delay, during which a new server would be open. `firewalls.use` brings the firewall as it is:
  `networking.inbound` does not apply to it.
- Managed resources are named `scarpenter-<cluster>-<kind>-<location>[-hash]` (at most 63 characters) and
  carry the ownership labels (`cluster`, `nodeclass`, `managed-by`, `resource-kind`) and the label
  `scarpenter.sparecores.com/location`, because firewalls and placement groups are project-wide on Hetzner and
  SCarpenter counts them per location. Delete only touches what carries this cluster's marker; a resource
  in use is `Retryable`. The delete order is servers, volumes, placement groups, firewalls.
- Nothing is a vendor default: there is no `Default` for any kind.

## What your IaC provides

1. Nothing for the Flatcar snapshots: the driver builds them. Only with `--hcloud-build-images=false` or an
   `images` selector: the snapshots (both architectures, the three labels).
2. Optionally a private network and a firewall per location (`networks.use`, `firewalls.use`).
3. The controller's own read-write token, in a Secret.

SCarpenter creates without `use`: a deny-inbound firewall per location (`idleTTL`), placement groups and
volumes.

## Labels and names

Label keys are `scarpenter.sparecores.com/<key>`. A label value is at most 63
characters of `[A-Za-z0-9._-]`, starting and ending alphanumeric: a value that does
not fit becomes its first 50 valid characters, `-` and an 8-character hash of the
whole value. The same function runs on write and on lookup, so lookups by the long
name find the label; the original cannot be read back from a shortened label.


`scarpenter.sparecores.com/capacity-type` is `on-demand`. The ownership labels of managed resources add
`scarpenter.sparecores.com/location`.

## States, references and provider IDs

| Server status | Instance state |
|---|---|
| `initializing`, `starting` | pending |
| `running`, `migrating`, `rebuilding`, `unknown` | running |
| `stopping`, `off`, `deleting` | terminating |

`off` is terminating on purpose (the stopped-node rule): a powered-off server still
bills and is no node, so it stays listed for the garbage collector and `Delete`
removes it. The instance reference is `<location>/<server ID>`; the provider ID
`scarpenter://hcloud/<location>/<nodeclaim>`. A location is its own (dummy) zone.
Addresses are the public IPv4, `<prefix>::1` of the IPv6 /64 and the private
network IPs. With a private network the server's default route is the public interface, so with the
`direct` template the driver reports the network's IPv4 range (`ip_range`) as the node IP range and the
kubelet registers the server's address inside it ([node bootstrap](node-bootstrap.md#the-node-ip-on-a-private-network));
Hetzner hands out the private address by DHCP, which Flatcar runs on every interface; that it arrives in time on
a Hetzner server is unverified.

`Project.Delete` refuses a server that lacks this cluster's `managed-by` and
`cluster` labels, treats `not_found` and an unparseable reference as gone, waits for
the delete action and deletes the server's Primary IPs that stayed unassigned
without `auto_delete` and carry this cluster's `managed-by` and `cluster` labels.
Right after the create call the driver labels the server's auto-created Primary IPs
with the cluster, `managed-by` and nodeclaim labels, so its own IPs are cleaned up
whatever their `auto_delete` is. If labelling fails it is logged and the create goes on:
the worst case is a leaked IP. A Primary IP someone else attached to the node (no
labels) and a volume attached after the create are never deleted; the volume is
only detached with the server. Primary IPs of servers created before the
labelling existed carry no labels, so Delete does not clean them up (a cost
only if their `auto_delete` is false).


## Quotas and availability

Hetzner's project limits (servers, Primary IPs, volumes, networks, firewalls, placement groups) are not
readable through the API. The path is reactive: `resource_limit_exceeded` is `QuotaExceeded` and marked
**account-wide**, so the other locations are not tried for the same limit. With `--hcloud-server-limit`
(`SCARPENTER_HCLOUD_SERVER_LIMIT`, chart `vendors.hcloud.serverLimit`; default 0, unknown) the driver reports one
global bucket `servers` (unit `instances`; usage is every server of the project, also those of other owners;
consumption 1 for every type, none for a capacity type other than on-demand), so headroom is known before a launch.
Set it to the project's server limit as the console shows it. The value is configuration, not read from Hetzner, so it
goes stale when the limit is changed in the console. Without it no quota gauge exists and only the vendor's refusals
limit a launch.

**Availability.** `LaunchableTypes(location)` is one `GET /server_types` (cached 3 minutes, which also serves the
root disk of a type): a type is launchable in a location when its entry there is `available` and not past
`deprecation.unavailable_after`. This replaces the removed `datacenters.server_types.available`.

`CreateInstance` refuses a launch whose image `disk_size` is bigger than the type's disk (from the cached table, no
call): `Unsupported`, code `ImageDiskTooBig`, per type and image. As a backstop, the create error `image disk is
bigger than server type disk` is `Unsupported` too (matched by message, case-insensitively: the API gives it no
code of its own), so it is not retried.

## Billing

Hourly, rounded up per started hour; deleting is the only thing that ends the charge (a powered-off server
bills). `Instance.BillingStart` is the server's `created`: Hetzner bills once the creation has completed, so a
boundary computed from `created` falls early, the safe side. `DeleteInstance` returns when the delete action is
done. The rule is reported **unverified** (`Verified: false`): the live check of the L5 lane must show that periods
count from the creation of the server and not from the clock hour (create, delete at 59 and 61 minutes, read the
hours billed) before retention is enabled for Hetzner ([plan 23](../plans/v1/done/23-billing-retention.md)).

## Error mapping

By the API's `error.code`, never by message. A response without a JSON error body
is classified by its HTTP status alone: 429 is `Retryable` `RateLimited` (the SDK
retries only the JSON `rate_limit_exceeded`, and the contract has no delay hook, so
`Retry-After` is not read; the core's backoff applies), 5xx is `Retryable`
`ServerError`, any other status `Fatal`. Every code and status is pinned by a table test.

| Class | Codes |
|---|---|
| `InsufficientCapacity` | `resource_unavailable`, `placement_error`, `no_space_left_in_location`, `PlacementFull` (driver) |
| `Unsupported` | `invalid_input` whose fields are all `server_type`, `location` or `image`; `invalid_server_type` |
| `QuotaExceeded`, account-wide | `resource_limit_exceeded` |
| `ZoneUnusable` | `no_subnet_available`, `ip_not_available` |
| `Retryable` | `rate_limit_exceeded`, `server_error`, `bad_gateway`, `timeout`, `unavailable`, `conflict`, `locked`, `maintenance`, `robot_unavailable`, `service_error`, `uniqueness_error`, `resource_in_use`, deadlines, transport errors |
| `NotFound` | `not_found` |
| `Fatal` | everything else (`unauthorized`, `forbidden`, `json_error`, `protected`, other `invalid_input`, ...) |


`resource_in_use` on a resource delete is `Retryable` (the dependency is still on its way out).

## In-memory fake

`fake.Fake` implements `API`: six locations with network zones, server types with per-location `available` and
`deprecation`, labelled snapshot images of both architectures, servers with the status machine (initializing,
starting, running, stopping, off, deleting; `Tick` steps it, waiting for an action completes it), unique names
(`uniqueness_error`), label selectors (equality, set and presence forms), 50-per-page pagination counted as requests,
Primary IPs with `auto_delete` and the unassigned state, networks with subnets by network zone, firewalls with
`applied_to`, spread placement groups with the 10-server limit, volumes (location-bound, attached at create, outliving
servers), project limits raising `resource_limit_exceeded` (foreign servers count), a `RateLimit` counter with a 429
mode, per-call error injection and servers of other owners. The `POST /servers` body is pinned by a golden test through
the real SDK. The conformance suite runs once per managed kind (`firewalls`, `placementGroups`, `volumes`); the
resolution-order cases of the suite are not run because Hetzner has no default resource to arrange, and are covered
through the real engine in the driver's own tests.

## Deferred

Spot (does not exist), private-only servers, `networks.create`, per-run private networks and the isolation levels that
need them, several projects per controller, Floating IPs, load balancers, snapshots as node roots, image import for any other vendor (ADR-030 is
Hetzner only).

## What is not verified against Hetzner yet

The full L5 lane passed on Hetzner (2026-11-22). This list is from before that run and has not been reviewed
against it: its facts are from the API documentation and the in-memory fake (plan 15, "Unverified facts"):

- the responses of `resource_unavailable`, `placement_error` and the `invalid_input` field names for an unsupported
  location or architecture; the `details.limits[].name` values; `no_subnet_available`;
- that a firewall without rules drops all inbound traffic (the deny-inbound default is the plan's reading);
- whether Primary IPs created with a server are deleted with it (`auto_delete`); the cleanup after the delete is the safety net;
- the address Flatcar uses on the IPv6 /64 (`::1`), and IPv6 provisioning by the Flatcar image;
- whether Ignition's metadata fetch works on a server without a public interface (the reason private-only is deferred);
- whether a placement group may have members in two locations;
- whether Keeper's server prices exclude the Primary IPv4, and the unit of `storage_size`;
- the billing rule (above);
- whether a create without `ssh_keys` has account side effects (a root password in the response).
