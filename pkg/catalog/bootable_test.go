/*
This Source Code Form is subject to the terms of the Mozilla Public
License, v. 2.0. If a copy of the MPL was not distributed with this
file, You can obtain one at https://mozilla.org/MPL/2.0/.
*/

package catalog_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/SpareCores/sc-keeper-go/columnar"

	"github.com/SpareCores/scarpenter/pkg/catalog"
)

// A null bootable_storage_ids is unknown (nil), an empty list is "the local disk
// only" (empty, not nil), a list stays a list.
func TestBootableStorageRowsKeepNullAndEmptyApart(t *testing.T) {
	rows, err := columnar.DecodeRows[catalog.ServerStorageRow](strings.NewReader(`{
		"server_id": ["a", "b", "c"],
		"compatible_storage_ids": [["gp3"], null, []],
		"bootable_storage_ids": [["gp2", "gp3"], [], null]}`), -1)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 3 {
		t.Fatalf("%d rows", len(rows))
	}
	names := map[string]string{}
	got := map[string][]string{}
	for _, r := range rows {
		got[r.ServerID] = catalog.BootableStorageNames(r.BootableStorageIDs, names)
	}
	if !slices.Equal(got["a"], []string{"gp2", "gp3"}) {
		t.Errorf("a list: %v", got["a"])
	}
	if got["b"] == nil || len(got["b"]) != 0 {
		t.Errorf("[] must stay empty and non-nil: %#v", got["b"])
	}
	if got["c"] != nil {
		t.Errorf("null must stay nil: %#v", got["c"])
	}
	// The compatible list keeps its rule: empty means unknown.
	if c := catalog.CompatibleStorageNames(rows[2].CompatibleStorageIDs, names); c != nil {
		t.Errorf("an empty compatible list is unknown: %#v", c)
	}
}

// Ids stand for themselves except where Keeper's ids are numbers (GCP), which
// are resolved to the names of the storage table; a number the table does not
// have is skipped, and a list that resolves to nothing is unknown.
func TestBootableStorageNamesResolveNumericIDs(t *testing.T) {
	names := map[string]string{"30007": "pd-balanced", "30014": "hyperdisk-balanced", "30017": "hyperdisk-balanced-high-availability"}
	for name, tc := range map[string]struct {
		ids  []string
		want []string
	}{
		"numbers become names":      {[]string{"30007", "30014", "30017"}, []string{"pd-balanced", "hyperdisk-balanced", "hyperdisk-balanced-high-availability"}},
		"a number without a row":    {[]string{"30007", "99999"}, []string{"pd-balanced"}},
		"only numbers without rows": {[]string{"99999"}, nil},
		"names stay as they are":    {[]string{"maxiops", "gp3a"}, []string{"maxiops", "gp3a"}},
	} {
		got := catalog.BootableStorageNames(tc.ids, names)
		if !slices.Equal(got, tc.want) || (tc.want == nil) != (got == nil) {
			t.Errorf("%s: %#v, want %#v", name, got, tc.want)
		}
	}
}
