# Labels and annotations

The labels and annotations SCarpenter owns, all in the `scarpenter.sparecores.com`
domain. The Go constants are in `pkg/apis/v1alpha1/labels.go`. The domain is a
restricted label domain of Karpenter core (ADR-015): a NodePool template cannot
set labels in it, and a typo is rejected instead of silently matching nothing.
The labels below are registered as well-known labels, so NodePools and Pods may
select on them.

The catalog (plan 03) defines every selectable key on every instance type, with
`DoesNotExist` where the value is unknown, and stamps them on NodeClaims and
Nodes. This page is the list of names; what each value means and which Keeper
field it comes from is in [Labels and offerings](labels-and-offerings.md).

## Labels

Prefix `scarpenter.sparecores.com/` omitted in the first column.

| Label | Example | Kind |
|---|---|---|
| `vendor` | `aws` | enum |
| `api-reference` | `m7i.large` | enum |
| `family` | `m7i` | enum; Keeper's `series` (the hardware line: `m7i`, `n2`, Hetzner `cx`, `cpx`, `ccx`, `cax`), or its `family` where a vendor has no series (UpCloud, Vultr bare metal). Keeper's own `family` is a broad class ("General Purpose") for most vendors since sc-crawler 0.10.4; there is no label for it |
| `zone-id` | `use1-az1` | enum |
| `cpu-manufacturer`, `cpu-family`, `cpu-allocation` | `AMD`, `EPYC`, `Dedicated` | enum |
| `hypervisor` | `nitro` | enum: `bare-metal`, `nitro`, `xen`, `kvm`, `hyper-v`; Keeper's `hypervisor` |
| `accelerator-count`, `accelerator-memory-mib` | `1`, `24576` | integer |
| `accelerator-manufacturer`, `accelerator-model`, `accelerator-type` | `NVIDIA`, `L4`, `GPU` | enum |
| `nvidia-driver-branch`, `nvidia-driver-version`, `nvidia-driver-flavor` | `570`, `570.211.01`, `open` | enum, on NVIDIA GPU types; the driver the node boots with ([GPU types](labels-and-offerings.md#gpu-types)) |
| `vcpus`, `cpu-cores` | `8` | integer |
| `memory-mib`, `memory-per-vcpu-mib` | `32768` | integer |
| `cpu-clock-mhz`, `cpu-l2-per-core-kib`, `cpu-l3-mib` | `3700` | integer |
| `hyperthreading` | `false` | boolean |
| `network-baseline-mbps`, `network-peak-mbps` | `12500` | integer |
| `local-storage-gb`, `local-storage-count` | `474`, `1` | integer |
| `cpu-flag-<flag>` | `true` | boolean, for the flags in `spec.catalog.cpuFlagLabels` |
| `metric-<name>`, `metric-<name>-pct` | `2150`, `93` | integer, for the metrics of `spec.metrics`; `-pct` is the percentile (100 is best) |
| `metric-<name>-per-usd` | `5400` | integer, on offerings: score per USD per hour |
| `selection` | `fast-single-core` | membership in `spec.selections` |
| `storage-profile`, `network-profile`, `placement-profile` | `db-io2`, `default` | profile names; `default` means no profile applies |
| `placement-group` | `pg-bench-1` | run key: free-form, not defined on instance types |
| `country`, `continent`, `city`, `state` | `de`, `europe` | on offerings |
| `green-energy` | `true` | on offerings |

Karpenter's own labels (`node.kubernetes.io/instance-type`,
`topology.kubernetes.io/region`, `topology.kubernetes.io/zone`,
`karpenter.sh/capacity-type`, `kubernetes.io/arch`) are used as usual; instance
types are named `<vendor>.<api_reference>` (ADR-008).

The per-NodeClass keys (`metric-*`, `cpu-flag-*`) must be registered with
Karpenter core too: core rejects keys of a restricted domain that are not
well-known, in NodePool requirements and in Pod requirements alike, and
rejects offerings that define a key core does not know (an unregistered
`-per-usd` key would exclude every benchmarked type). The
static labels above are registered by the API package; the dynamic ones by the
operator at start-up (`Operator.RegisterLabelKeys`, plan 03):

- `cpu-flag-<flag>` comes from a closed, curated set of CPU flags: the items of
  `spec.catalog.cpuFlagLabels` are an enum in the CRD.
- `metric-<name>`, `metric-<name>-pct` and `metric-<name>-per-usd` are
  registered at controller start-up, before core's controllers start, from the
  SCNodeClasses that exist then. A metric added or renamed afterwards is not
  selectable until the controller restarts: the catalog does not stamp them on
  instance types until then, and the SCNodeClass reports a `RestartRequired`
  condition naming the keys.

## Annotations on SCNodeClasses

| Annotation | Meaning |
|---|---|
| `scarpenter.sparecores.com/publish-offered` | `"true"` makes the controller publish the offered instance types of the class as ConfigMaps in its namespace ([the listing](labels-and-offerings.md#the-offered-listing)). Not part of the spec, no drift. |

## Annotations on NodeClaims

| Annotation | Meaning |
|---|---|
| `scarpenter.sparecores.com/instance-ref` | The driver's opaque instance reference, for example `us-east-1/i-0abc`. |
| `scarpenter.sparecores.com/nodeclass-hash` | The vendor's drift hash at launch. |
| `scarpenter.sparecores.com/nodeclass-hash-version` | Version of the hash computation. |
| `scarpenter.sparecores.com/price` | Hourly price at launch, USD: the instance plus the selected settings (volumes, public IPv4). Also set when the NodeClaim is described from an existing instance after a replayed launch (then for the NodeClass defaults). |
| `scarpenter.sparecores.com/price-incomplete` | `"true"` when the price misses components the data does not have (provisioned IOPS and throughput, dedicated tenancy). |
| `scarpenter.sparecores.com/resources` | JSON `{"subnets": ["subnet-0abc"], "volumes": [...]}`: the IDs of the vendor resources the node was launched with, whether a `use` selector resolved them or SCarpenter manages them, by kind. A later re-resolution that finds other resources changes new launches only, never a running node. Absent when the launch used no vendor resource. |
| `scarpenter.sparecores.com/profile-hashes` | JSON `{"storage/db-io2": "<hash>"}`: the hashes of the profile blocks the node was launched with. A node drifts when one of them changes or the profile is removed ([drift](node-settings.md#drift)). Absent on the default route. |
| `scarpenter.sparecores.com/billing-start` | The vendor's own billing-start stamp of the instance, RFC 3339 (to the second, never later than the vendor's). `Create` returns it; core merges it into the NodeClaim and copies it to the Node at registration. Absent when the driver records none (billing retention then does not hold the node). See [billing retention](controller.md#billing-retention). |
| `scarpenter.sparecores.com/public-ipv4`, `scarpenter.sparecores.com/public-ipv6` | The instance's public IPv4 and IPv6 address, set by `Create` when the instance already has them and kept by the garbage collection controller once the Node exists, with the same values on the Node (see below). A family the instance has no address of has no annotation; an empty value is never written. See [public addresses](controller.md#public-addresses). |

## Annotations and taints on Nodes

Set by the billing retention controller ([controller reference](controller.md#billing-retention)), only on the Nodes of a NodeClass
with `spec.billing.retainUntilPeriodEnd: true`, except where a row says otherwise:

| Key | Meaning |
|---|---|
| `scarpenter.sparecores.com/retain-until` (annotation) | The deadline (RFC 3339) until which the node is held. It is also the marker that SCarpenter set `karpenter.sh/do-not-disrupt` on the node: only then does the controller remove that annotation, a `do-not-disrupt` without the marker is the user's and is never touched. |
| `scarpenter.sparecores.com/hold-released-until` (annotation) | A release under pressure was blocked by the NodePool's disruption budget, so the node lost its hold until this time (the end of its current period, RFC 3339): it is an ordinary empty node for Karpenter's emptiness meanwhile. Removed with the next hold, or when the node stops qualifying. |
| `scarpenter.sparecores.com/billing-start` (annotation) | Copied from the NodeClaim at registration (see above), or written by the controller from the cloud provider for a node whose NodeClaim has none. |
| `scarpenter.sparecores.com/public-ipv4`, `scarpenter.sparecores.com/public-ipv6` (annotations) | The instance's public addresses, kept by the garbage collection controller on every Node whose NodeClaim names it ([public addresses](controller.md#public-addresses)), also without billing retention. |
| `scarpenter.sparecores.com/gpu-pending` (taint, `NoSchedule`) | On every NVIDIA GPU node from registration until its driver check passed (ADR-031). Removed by the controller when the Node has the label below, or at once from a node without `nvidia-driver-branch`. List it in the NodePool's `startupTaints`. |
| `scarpenter.sparecores.com/gpu-ready` (label) | `true` or `false`, set by the node's own check with the kubelet's credentials; `false` makes the controller delete the NodeClaim. |
| `scarpenter.sparecores.com/releasing` (taint, `NoSchedule`) | The node is being released at the end of its paid period (or under pressure: the taint's value is `period-end`, `limit`, `quota` or `max-retained`). Put on for the 5 seconds before the final check and left until the node is gone. |

## Interruption annotations

Written on the Node by whoever finds a spot or preemptible interruption notice (the node agent with the kubelet's credentials, or the
controller's poller), and copied to the NodeClaim by the [interruption controller](controller.md#interruption), which writes back the
effective deadline. A Node or NodeClaim that has them was announced for reclaim; the NodeClaim also has the conditions `Interrupted` and
`DisruptionReason`, reason `SpotInterrupted`.

| Annotation | Meaning |
|---|---|
| `scarpenter.sparecores.com/interruption` | The reason: `SpotInterrupted` (the vendor announced the reclaim). Another value is ignored, with an `InterruptionIgnored` Event. |
| `scarpenter.sparecores.com/interruption-deadline` | When the vendor takes the instance away, RFC 3339. The controller clamps it into the driver's notice window (a missing or unparsable one is the vendor's shortest notice from now) and records the clamped value. |
| `scarpenter.sparecores.com/interruption-source` | Who found the notice: `instance-metadata` (the node agent) or `vendor-api` (the controller's poller). Anything else is read as `instance-metadata`. |

A spot instance that vanished without a notice has no annotations; its NodeClaim gets the `Interrupted` condition with the reason
`ReclaimedWithoutNotice` (or `SpotInterrupted` when the driver says the vendor reclaimed it), and an on-demand one only an `InstanceVanished` Event
([silent reclaim](controller.md#silent-reclaim)).

The controller also sets `karpenter.sh/nodeclaim-termination-timestamp` on the NodeClaim (Karpenter's own annotation) to the deadline less
`--interruption-margin` (or earlier, when the NodeClaim's `terminationGracePeriod` ends first).
