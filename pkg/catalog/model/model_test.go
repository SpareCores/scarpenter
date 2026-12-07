/*
This Source Code Form is subject to the terms of the Mozilla Public
License, v. 2.0. If a copy of the MPL was not distributed with this
file, You can obtain one at https://mozilla.org/MPL/2.0/.
*/

package model_test

import (
	"testing"

	"github.com/SpareCores/scarpenter/pkg/apis/v1alpha1"
	"github.com/SpareCores/scarpenter/pkg/catalog/model"
)

// Keeper's labels and the enum spellings both normalise to the label values;
// empty and names this version does not know are unknown.
func TestNormalizeHypervisor(t *testing.T) {
	for in, want := range map[string]string{
		"Bare metal": v1alpha1.HypervisorBareMetal, "BARE_METAL": v1alpha1.HypervisorBareMetal,
		"bare-metal": v1alpha1.HypervisorBareMetal, " bare  metal ": v1alpha1.HypervisorBareMetal,
		"Nitro": v1alpha1.HypervisorNitro, "NITRO": v1alpha1.HypervisorNitro, "nitro": v1alpha1.HypervisorNitro,
		"Xen": v1alpha1.HypervisorXen, "XEN": v1alpha1.HypervisorXen,
		"KVM": v1alpha1.HypervisorKVM, "kvm": v1alpha1.HypervisorKVM,
		"Hyper-V": v1alpha1.HypervisorHyperV, "HYPER_V": v1alpha1.HypervisorHyperV,
		"": "", "QEMU": "", "VMware": "", "unknown": "",
	} {
		if got := model.NormalizeHypervisor(in); got != want {
			t.Errorf("NormalizeHypervisor(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestIsBareMetal(t *testing.T) {
	for h, want := range map[string]bool{v1alpha1.HypervisorBareMetal: true, v1alpha1.HypervisorKVM: false, "": false} {
		if got := (&model.Server{Hypervisor: h}).IsBareMetal(); got != want {
			t.Errorf("IsBareMetal with %q = %v, want %v", h, got, want)
		}
	}
}
