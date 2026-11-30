# Run GPU workloads

What the Helm chart ships for NVIDIA GPU nodes, and how a Pod uses it. GPU nodes
themselves (the driver, the labels, `nvidia.com/gpu`) are described in the
[node bootstrap reference](../reference/node-bootstrap.md#nvidia-gpu-nodes). A Pod
that requests `nvidia.com/gpu` gets a node of a supported NVIDIA type from a NodePool
that lists the startup taint (below).

## What the chart installs

The device plugin is on by default, the RuntimeClass is off by default; they are independent of each other.

| Value | Object | Purpose |
|---|---|---|
| `nvidia.runtimeClass.create` (default `false`) | RuntimeClass `nvidia` (handler `nvidia`) | The containerd runtime handler that GPU nodes register. k3s ships a RuntimeClass `nvidia` with the same handler, as does a cluster with the NVIDIA GPU operator, and Helm cannot adopt an existing object: set it to `true` only where the cluster has no RuntimeClass `nvidia`. The device plugin needs one to exist. `runc` stays the default there, so a Pod gets GPUs only with `runtimeClassName: nvidia`. |
| `nvidia.devicePlugin.enabled` | DaemonSet `<release>-nvidia-device-plugin` | Advertises `nvidia.com/gpu`. Karpenter initializes a GPU node only after the resource is registered. |

The DaemonSet:

- runs only on nodes with the label `scarpenter.sparecores.com/nvidia-driver-branch`
  (set on the NVIDIA types that boot the driver), so other nodes pay nothing;
- uses `runtimeClassName: nvidia`, `priorityClassName: system-node-critical`, and
  requests 10m CPU and 64Mi memory (Karpenter counts this on GPU types only);
- uses NVIDIA's image from `nvcr.io/nvidia/k8s-device-plugin`, pinned by digest
  (`nvidia.devicePlugin.image.repository` points it at a mirror, for example
  where nvcr.io is slow or blocked);
- mounts the kubelet's `/var/lib/kubelet/device-plugins` as a hostPath, which
  Pod Security `baseline` and `restricted` namespaces refuse: install the chart in
  a namespace that enforces `privileged`, or turn the device plugin off;
- uses the environment variable strategy (no CDI), which works through the
  `nvidia` handler.

## The GPU pending taint

A GPU node registers with the taint `scarpenter.sparecores.com/gpu-pending:NoSchedule` and keeps it until its
driver check passed, so that Pods land only on a node whose GPUs work and the driver work does not count against
Karpenter's 15 minute registration timeout. A NodePool that can launch GPU types, a mixed CPU and GPU pool too, lists it, so that Karpenter plans Pods onto the new
node and waits for the taint's removal (the controller clears it at once from the pool's CPU nodes):

```yaml
spec:
  template:
    spec:
      startupTaints:
        - {key: scarpenter.sparecores.com/gpu-pending, effect: NoSchedule}
```

Without it Karpenter treats the taint as permanent and may launch more nodes than the Pods need, so SCarpenter does not offer the
NVIDIA types to a NodePool that lacks it (the controller logs it once per NodePool). Adding the startup taint to an existing NodePool
changes its hash: the pool's nodes drift and are replaced, within its disruption budgets. A node whose
check fails keeps the taint and never takes a Pod; the controller deletes its NodeClaim at once (or 30 minutes after the node's creation if
the check never reports), and Karpenter replaces the node ([node bootstrap](../reference/node-bootstrap.md#nvidia-gpu-nodes)).

### A NodePool without the startup taint

A NodePool that does not list the taint is not offered the NVIDIA types: they are left out of its
instance types, the controller logs it once per NodePool, and a Pod that requests GPUs finds no node there. This is
expected, and it is what keeps an existing cluster working when it upgrades: such a pool behaves as before
and launches no GPU node. To use GPU types, add the startup taint (the pool's nodes drift and are replaced, within its
disruption budgets).

### GPU types in a general NodePool

A pool that lists the taint offers its GPU types to every Pod, not only to those that request GPUs. Karpenter
launches the cheapest type that fits, and SCarpenter tries the candidates in price order, so a Pod without a GPU
request gets a GPU node only when no cheaper type fits it (a very large memory or vCPU shape, or a
selector that only GPU types match). A GPU node costs more than a CPU type of the same size, but it is not always more than
a very large one. If you do not want that, keep the GPU types out of the general pools with the requirement
`scarpenter.sparecores.com/accelerator-count DoesNotExist` and give GPU Pods their own pool, which lists the taint.

### AWS GPU families that are dropped

The `g5g` (arm64) and `g6f` and `gr6f` (fractional L4) families are never offered; the reasons are in the
[AWS driver reference](../reference/aws-driver.md#gpu-instance-types).

## Taints

A node with a taint that the device plugin does not tolerate never gets its Pod,
never registers `nvidia.com/gpu`, and never initializes. The default
`nvidia.devicePlugin.tolerations` is therefore `[{operator: Exists}]`: every
taint. The taints GPU NodePools usually carry are `nvidia.com/gpu` (the common
convention) or a key of your own; if you want a narrower rule, set the list, for
example `[{key: nvidia.com/gpu, operator: Exists}]`. A taint that is not in the
list is your responsibility.

## Driver branch and Flatcar release

The driver is Flatcar's prebuilt sysext, so the NodeClass's Flatcar release decides which GPU
types are offered. Stable 4757.2.x builds the branches 535, 550 and 570. Blackwell GPUs (RTX PRO
4500 and 6000: AWS `g7` and `g7e`; B200, B300, GB200 and GB300) need the open kernel modules of
branch 580, so they need a Flatcar release that builds 580: beta 4865.1.0 or later. On a stable
release they are dropped with the reason `GPUNoDriverBranch`. For example:

```yaml
spec:
  flatcar:
    channel: beta
    version: "4865.1.0"
```

The 8-GPU B200 and B300 systems (`p6-b200`, `p6-b300`) are dropped with `GPUNVSwitch` on every
release (they need the NVLink subnet manager, which Flatcar does not ship). The
[offerings reference](../reference/labels-and-offerings.md#gpu-types) has the table per release.

## Using another device plugin or the GPU operator

Leave `nvidia.runtimeClass.create` at `false` and set `nvidia.devicePlugin.enabled=false`.
Your RuntimeClass must be named `nvidia` with the handler `nvidia` for the
Pods below, and your device plugin must register `nvidia.com/gpu`.

## A GPU Pod

A GPU Pod needs both `runtimeClassName: nvidia` and an `nvidia.com/gpu` request:

- With both, the device plugin passes the GPUs it chose in the container's
  `NVIDIA_VISIBLE_DEVICES`, and the `nvidia` handler's hook mounts exactly those
  devices and the driver libraries.
- With the request but without the runtime class, the Pod lands on a GPU node and
  holds the GPUs, but `runc` ignores the variable: the container sees no GPU and no
  driver library, and nothing warns about it.
- With the runtime class but without a request, nothing places the Pod on a GPU
  node (elsewhere its sandbox fails: the handler does not exist there), and on a
  GPU node an image that sets `NVIDIA_VISIBLE_DEVICES=all` (every CUDA base image)
  sees every GPU of the node, outside the device plugin's accounting. Use the
  runtime class only together with a request.

```yaml
apiVersion: v1
kind: Pod
metadata:
  name: gpu-smoke
spec:
  runtimeClassName: nvidia
  restartPolicy: Never
  containers:
    - name: smi
      image: nvcr.io/nvidia/cuda:12.6.0-base-ubuntu24.04
      command: [nvidia-smi]
      resources:
        limits:
          nvidia.com/gpu: 1
```
