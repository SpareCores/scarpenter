# SCarpenter documentation

To get started, [install SCarpenter](how-to-guides/install.md), then set up a
[cloud provider](how-to-guides/README.md#cloud-providers).

| Section | What it has |
|---|---|
| [How-to guides](how-to-guides/README.md) | Steps for one goal: install, set up a provider, choose a network, handle spot interruptions |
| [Reference](reference/README.md) | The `SCNodeClass` API, the controller's flags and Helm values, labels, and each driver |
| [Explanation](explanation/README.md) | Background: where the boot images come from, and why things work as they do |
| [Tutorials](tutorials/README.md) | None yet; see the [illustrated walkthrough](https://sparecores.github.io/scarpenter/demo/#play) |
| [Examples](examples/) | `SCNodeClass` manifests for every provider |

## For contributors

- [Test and develop](how-to-guides/testing.md) — the dev container and the test lanes.
- [Testing and releasing](how-to-guides/testing-and-releasing.md) — the real-cloud
  tests and the release process.
- [Decisions (ADRs)](explanation/DECISIONS.md) — what was chosen, what was rejected, and why.
- [Driver contract](reference/driver-contract.md) — what a vendor driver implements.
- [Documentation guide](documentation-guide/README.md) — where new docs go and the
  templates to use. The sections above follow [Diátaxis](https://diataxis.fr/).
- [Implementation plans](plans/v1/) — the work orders of v1 ([done](plans/v1/done/),
  [in progress](plans/v1/wip/)); start with the [overview](plans/v1/wip/00-overview.md).
