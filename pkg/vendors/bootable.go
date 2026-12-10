/*
This Source Code Form is subject to the terms of the Mozilla Public
License, v. 2.0. If a copy of the MPL was not distributed with this
file, You can obtain one at https://mozilla.org/MPL/2.0/.
*/

package vendors

import (
	"errors"
	"fmt"
	"slices"
)

// CodeNotBootable is the code of the Unsupported error of a launch whose boot
// volume type the instance type cannot boot from (Keeper's bootable storage).
const CodeNotBootable = "NotBootable"

// BootableUnknownReason is why a type is not offered: the driver has to pick
// the boot volume type, and Keeper has no bootable storage data for the type.
func BootableUnknownReason(apiReference string) string {
	return "Keeper has no bootable storage data for " + apiReference
}

// Bootable reports whether the type boots from the storage type (by Keeper's
// name). Unknown (nil) data boots from nothing: drivers drop such a type with
// BootableUnknownReason.
func (it CatalogType) Bootable(storage string) bool {
	return slices.Contains(it.BootableStorage, storage)
}

// NotBootableReason says why the type cannot boot from the storage type ("" is
// for a driver that has no boot volume type to name): the detail of a dropped
// type and the text of NotBootable.
func NotBootableReason(it CatalogType, storage string) string {
	switch {
	case it.BootableStorage == nil:
		return BootableUnknownReason(it.APIReference)
	case storage == "":
		return fmt.Sprintf("%s has no boot volume type the driver can use (Keeper lists %v)", it.APIReference,
			it.BootableStorage)
	}
	return fmt.Sprintf("%s cannot boot from %s volumes (Keeper lists %v)", it.APIReference, storage, it.BootableStorage)
}

// NotBootable is the Unsupported error of a launch with a boot volume type the
// type cannot boot from. It is PreLaunch: no vendor call was made.
func NotBootable(it CatalogType, storage string) error {
	return AsPreLaunch(NewError(Unsupported, CodeNotBootable, errors.New(NotBootableReason(it, storage))))
}
