# Explanation

Background: why SCarpenter works the way it does.

- [Flatcar images](flatcar-images.md) — where the boot image of each vendor comes from,
  who creates it, and how a pinned version finds it.
- [Image copies](image-copies.md) — why the controller copies the boot image into a
  region only when a launch wants it, and when it deletes the copy.
- [OCI bare metal](oci-bare-metal.md) — running OCI bare metal shapes with the Spare Cores
  Flatcar iSCSI image, and why the stock image fails.
- [Vendor capabilities](vendor-capabilities.md) — a research snapshot of 2026-11-05 about
  the storage, networking and placement options of eight vendors.

## For contributors

- [Decisions (ADRs)](DECISIONS.md) — what was chosen, what was rejected, and why.
- [v1 overview](../plans/v1/wip/00-overview.md) — the goals, architecture and design of v1.
