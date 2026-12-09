/*
This Source Code Form is subject to the terms of the Mozilla Public
License, v. 2.0. If a copy of the MPL was not distributed with this
file, You can obtain one at https://mozilla.org/MPL/2.0/.
*/

package gcp_test

import (
	"testing"

	"github.com/SpareCores/scarpenter/pkg/vendors"
)

// The boot disk is chosen from, and checked against, the types Keeper lists as
// bootable for the machine type.
func TestCreateChecksTheBootDisk(t *testing.T) {
	e := newEnv(t, envOptions{})
	for name, tc := range map[string]struct {
		bootable []string
		settings string
		refused  bool
	}{
		"the default on an e2":                         {bootable, `{}`, false},
		"a pinned bootable type":                       {bootable, `{"storage":{"root":{"diskType":"pd-ssd"}}}`, false},
		"hyperdisk-balanced pinned on an n2":           {bootable, `{"storage":{"root":{"diskType":"hyperdisk-balanced","sizeGb":64}}}`, true},
		"the default on a hyperdisk-only type":         {[]string{"hyperdisk-balanced"}, `{}`, false},
		"hyperdisk-balanced-high-availability only":    {[]string{"hyperdisk-balanced-high-availability"}, `{}`, true},
		"the high availability type is never the pick": {[]string{"hyperdisk-balanced-high-availability", "pd-ssd"}, `{}`, false},
		"no bootable data":                             {nil, `{}`, true},
		"nothing bootable":                             {[]string{}, `{}`, true},
	} {
		req := request(tc.settings)
		req.Type.BootableStorage = tc.bootable
		_, err := e.d.CreateInstance(t.Context(), req)
		if refused := vendors.CodeOf(err) == vendors.CodeNotBootable && vendors.IsClass(err, vendors.Unsupported); refused != tc.refused ||
			(err != nil && !tc.refused) {
			t.Errorf("%s: CreateInstance = %v, refused %v, want refused %v", name, err, refused, tc.refused)
		}
	}
}
