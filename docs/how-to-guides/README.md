# How-to guides

Steps for one goal each. Start with [Install SCarpenter](install.md), then set up
one or more [cloud providers](#cloud-providers).

## Install and use

- [Install SCarpenter](install.md) — what the cluster needs, the Helm install, the
  values that matter, upgrade and uninstall.
- [Choose a node network template](choose-a-network-template.md) — how nodes reach the
  cluster: `tailscale`, `direct`, or a custom Butane template.
- [Which types does a class offer](which-types-does-a-class-offer.md) — see the offered
  instance types of a NodeClass, and why the others are not.
- [Write node profiles](write-profiles.md) — storage, network and placement settings that
  workloads opt into with a label.
- [Bring your own vendor resources](bring-your-own-resources.md) — use your networks,
  subnets, security groups or placement groups, or let SCarpenter create them.
- [Run GPU workloads](run-gpu-workloads.md) — the NVIDIA device plugin and RuntimeClass
  of the chart, taints, and the Pod spec.
- [Handle spot interruptions](handle-spot-interruptions.md) — what a workload sees when a
  vendor reclaims a node, the grace period per vendor, and how to count interruptions.
- [Reuse nodes within the billing period](reuse-nodes-within-billing-period.md) — keep
  hourly billed nodes until the period already paid for is about to end.
- [Copy images on demand](copy-images-on-demand.md) — let the controller copy the Flatcar
  image into regions that have none.

## Cloud providers

Each guide takes an account to instances joining your cluster: the Flatcar image, the
credentials, the chart values, a first NodeClass and NodePool, checks and limits. The
status of each provider is in the [README](../../README.md#cloud-providers).

- [Set up AWS](set-up-aws.md)
- [Set up Oracle Cloud Infrastructure (OCI)](set-up-oci.md)
- [Set up OVHcloud Public Cloud](set-up-ovh.md)
- [Set up Google Cloud](set-up-gcp.md)
- [Set up Microsoft Azure](set-up-azure.md)
- [Set up Alibaba Cloud](set-up-alicloud.md)
- [Set up Hetzner Cloud](set-up-hcloud.md)
- [Set up UpCloud](set-up-upcloud.md)
- [Set up Vultr](set-up-vultr.md)

## For contributors

- [Test and develop](testing.md) — the dev container, the test lanes, generated files
  and CI.
- [Testing and releasing](testing-and-releasing.md) — when the real-cloud tests run and
  what they cost, the nightly canary, the release process, and adding a vendor lane.
