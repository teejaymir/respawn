// Usage sources: which areas use images, and who may see where exactly.

package media

import (
	"respawn/internal/auth"
)

// usageSources contains the permissions of every source registered via DefineUsageSource.
var usageSources = map[string][]auth.Permission{}

// DefineUsageSource registers the name under which an area reports its images (SyncUsagesInTx) and returns
// it; the name is at the same time the automatic tag. "Verwendet in" shows title and address of a usage only
// to people with at least one of the permissions, because the title may be that of a draft; everybody else
// sees just the kind. Call it only during package initialization, like auth.Define – so this package knows
// the areas without importing them.
func DefineUsageSource(name string, permissions ...auth.Permission) string {
	if _, isDefined := usageSources[name]; isDefined {
		panic("media: usage source defined twice: " + name)
	}
	if len(permissions) == 0 {
		panic("media: usage source without permission: " + name)
	}
	usageSources[name] = permissions
	return name
}

// hideForeignUsages empties title and address of all usages the viewer may not see. That an image is used
// and by which kind of source stays visible, it explains why the image cannot be deleted. A source nobody
// registered counts as not allowed, also for administrators.
func hideForeignUsages(items []Item, viewer *auth.CurrentUser) {
	for _, item := range items {
		for index, usage := range item.Usages {
			if !viewer.CanAny(usageSources[usage.SourceType]...) {
				item.Usages[index].Title, item.Usages[index].URL = "", ""
			}
		}
	}
}
