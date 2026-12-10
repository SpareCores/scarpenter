/*
This Source Code Form is subject to the terms of the Mozilla Public
License, v. 2.0. If a copy of the MPL was not distributed with this
file, You can obtain one at https://mozilla.org/MPL/2.0/.
*/

package catalog_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"testing"
	"time"
)

// The drivers read Keeper's bootable_storage_ids and compatible_storage_ids as
// they are. Five errors in them are reported in
// https://github.com/SpareCores/sc-crawler/issues/221; this test asserts the
// corrected data, one subtest per item of the issue, and guards that Keeper
// keeps serving it. It is opt-in: it reads the public endpoint
// https://keeper.sparecores.net/v2/server/<vendor>/<server_id> (no key; a few
// small requests, one server each) and is skipped unless SCARPENTER_KEEPER_LIVE=1:
//
//	SCARPENTER_KEEPER_LIVE=1 go test ./pkg/catalog -run TestKeeperStorageDataOfIssue221 -v
//
// Storage ids are Keeper's: GCP's are numbers (30013 hyperdisk-throughput, 30014
// hyperdisk-balanced, 30017 hyperdisk-balanced-high-availability).
func TestKeeperStorageDataOfIssue221(t *testing.T) {
	if os.Getenv("SCARPENTER_KEEPER_LIVE") != "1" {
		t.Skip("SCARPENTER_KEEPER_LIVE=1 reads the public Keeper API: see the comment of this test")
	}
	client := &http.Client{Timeout: 30 * time.Second}
	// storage returns the two lists of a server; a null list is nil, [] is empty.
	storage := func(t *testing.T, vendor, id string) (bootable, compatible []string) {
		t.Helper()
		// The unique query parameter bypasses CloudFront's one hour cache of the public API.
		resp, err := client.Get("https://keeper.sparecores.net/v2/server/" + url.PathEscape(vendor) + "/" + url.PathEscape(id) + "?nocache=" + strconv.FormatInt(time.Now().UnixNano(), 10))
		if err != nil {
			t.Fatalf("%s/%s: %v", vendor, id, err)
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s/%s: HTTP %d", vendor, id, resp.StatusCode)
		}
		var row struct {
			Bootable   []string `json:"bootable_storage_ids"`
			Compatible []string `json:"compatible_storage_ids"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&row); err != nil {
			t.Fatalf("%s/%s: %v", vendor, id, err)
		}
		return row.Bootable, row.Compatible
	}
	describe := func(l []string) string {
		if l == nil {
			return "null"
		}
		return fmt.Sprint(l)
	}
	hasAll := func(t *testing.T, what, server string, got []string, want ...string) {
		t.Helper()
		for _, w := range want {
			if !slices.Contains(got, w) {
				t.Errorf("%s of %s is %s, want it to contain %s", what, server, describe(got), w)
			}
		}
	}
	hasNone := func(t *testing.T, what, server string, got []string, not ...string) {
		t.Helper()
		for _, n := range not {
			if slices.Contains(got, n) {
				t.Errorf("%s of %s is %s, want it without %s", what, server, describe(got), n)
			}
		}
	}

	t.Run("1 upcloud PREMIUM boots from every tier", func(t *testing.T) {
		for _, id := range []string{"PREMIUM-1xCPU-1GB", "PREMIUM-80xCPU-512GB"} {
			boot, _ := storage(t, "upcloud", id)
			hasAll(t, "bootable", id, boot, "maxiops", "standard", "hdd")
		}
	})
	t.Run("2 upcloud STARTER boots from standard and hdd, not maxiops", func(t *testing.T) {
		for _, id := range []string{"STARTER-1xCPU-1GB", "STARTER-4xCPU-16GB"} {
			boot, _ := storage(t, "upcloud", id)
			hasAll(t, "bootable", id, boot, "standard", "hdd")
			hasNone(t, "bootable", id, boot, "maxiops")
		}
	})
	t.Run("3 alicloud has bootable data for the 23 types", func(t *testing.T) {
		types := make([]string, 0, 23)
		types = append(types, "ecs.c2.xlarge", "ecs.m2.xlarge", "ecs.e4.2xlarge", "ecs.e4.4xlarge", "ecs.s2.small")
		for _, size := range []string{"small", "large", "xlarge", "2xlarge"} {
			types = append(types, "ecs.s6-c1m2."+size, "ecs.s6-c1m4."+size)
		}
		for _, size := range []string{"xlarge", "2xlarge", "3xlarge", "4xlarge"} {
			types = append(types, "ecs.u0.c1m1."+size, "ecs.u0.c1m2."+size)
		}
		types = append(types, "ecs.u0.c1m8.3xlarge", "ecs.u0.c1m8.4xlarge")
		if len(types) != 23 {
			t.Fatalf("%d types in the test, the issue lists 23", len(types))
		}
		for _, id := range types {
			boot, _ := storage(t, "alicloud", id)
			if len(boot) == 0 {
				t.Errorf("bootable of %s is %s, want a non-empty list", id, describe(boot))
			}
			if id == "ecs.s2.small" {
				hasAll(t, "bootable", id, boot, "cloud_efficiency", "cloud_ssd")
			}
		}
	})
	t.Run("4 gcp c2d e2 n1 n2 n2d do not list hyperdisk", func(t *testing.T) {
		for id, name := range map[string]string{"334002": "e2-micro", "3001": "n1-standard-1", "901002": "n2-standard-2",
			"911002": "n2d-standard-2", "1100002": "c2d-standard-2"} {
			_, compat := storage(t, "gcp", id)
			if compat == nil {
				t.Errorf("compatible of %s (%s) is null", id, name)
			}
			hasNone(t, "compatible", id+" ("+name+")", compat, "30014", "30017")
		}
	})
	t.Run("5 gcp m4 lists hyperdisk-throughput", func(t *testing.T) {
		var ids []string
		for _, r := range [][2]int{{1770000, 1770002}, {1770101, 1770104}, {1770201, 1770206}} {
			for id := r[0]; id <= r[1]; id++ {
				ids = append(ids, fmt.Sprint(id))
			}
		}
		for _, id := range ids {
			_, compat := storage(t, "gcp", id)
			hasAll(t, "compatible", id+" (m4)", compat, "30013")
		}
	})

	// What must stay true.
	t.Run("guard gcp c4 boots from hyperdisk-balanced", func(t *testing.T) {
		boot, _ := storage(t, "gcp", "1762002")
		hasAll(t, "bootable", "1762002 (c4-standard-2)", boot, "30014")
	})
	t.Run("guard hcloud boots from the local disk only", func(t *testing.T) {
		for _, id := range []string{"108", "109", "100"} {
			boot, _ := storage(t, "hcloud", id)
			if boot == nil || len(boot) != 0 {
				t.Errorf("bootable of hcloud server %s is %s, want []", id, describe(boot))
			}
		}
	})
	t.Run("guard aws m7i.large does not boot from HDD", func(t *testing.T) {
		boot, _ := storage(t, "aws", "m7i.large")
		hasNone(t, "bootable", "m7i.large", boot, "st1", "sc1")
	})
}
