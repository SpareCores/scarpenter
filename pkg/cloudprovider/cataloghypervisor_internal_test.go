/*
This Source Code Form is subject to the terms of the Mozilla Public
License, v. 2.0. If a copy of the MPL was not distributed with this
file, You can obtain one at https://mozilla.org/MPL/2.0/.
*/

package cloudprovider

import (
	"testing"

	"sigs.k8s.io/karpenter/pkg/cloudprovider"
	"sigs.k8s.io/karpenter/pkg/scheduling"

	"github.com/SpareCores/scarpenter/pkg/apis/v1alpha1"
	"github.com/SpareCores/scarpenter/pkg/catalog/labels"
)

// The hypervisor label the catalog stamped on a type reaches the driver in the
// launch request's Type; a type without the label is not bare metal.
func TestHypervisorLabelReachesTheLaunchRequestType(t *testing.T) {
	for _, c := range []struct {
		name       string
		req        *scheduling.Requirement
		hypervisor string
		bareMetal  bool
	}{
		{"bare metal", labels.In(v1alpha1.LabelHypervisor, v1alpha1.HypervisorBareMetal), v1alpha1.HypervisorBareMetal, true},
		{"kvm", labels.In(v1alpha1.LabelHypervisor, v1alpha1.HypervisorKVM), v1alpha1.HypervisorKVM, false},
		{"unknown", labels.Absent(v1alpha1.LabelHypervisor), "", false},
	} {
		cand := &candidate{
			vendor: "oci", apiReference: "BM.Standard.E2.64",
			it: &cloudprovider.InstanceType{Name: "oci.BM.Standard.E2.64", Requirements: scheduling.NewRequirements(c.req)},
		}
		got := catalogTypeOf(cand)
		if got.Hypervisor != c.hypervisor || got.IsBareMetal() != c.bareMetal {
			t.Errorf("%s: hypervisor %q, IsBareMetal %v; want %q, %v", c.name, got.Hypervisor, got.IsBareMetal(), c.hypervisor, c.bareMetal)
		}
	}
}
