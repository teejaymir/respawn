package web

import "respawn/internal/auth"

// ---------- Menus: defined in code, filtered before rendering ----------

// MenuEntry is a link of a menu as defined in code (internal/server/menus.go). It shows
// only for viewers who have every permission of RequiresAll and, if RequiresAny is not
// empty, at least one of RequiresAny – the same rules the route behind it checks.
type MenuEntry struct {
	Name        string // compared with PageData.MenuItem resp. AreaMenuItem, e.g. "news"
	Label       string
	URL         string
	RequiresAll []auth.Permission
	RequiresAny []auth.Permission
	// IsForAdministrators: the route behind it is only for administrators, whatever permissions somebody has (auth.Guard.RequireAdministrator).
	IsForAdministrators bool
}

// MenuSection is a group of entries in a side menu with an optional heading.
type MenuSection struct {
	Heading string
	Entries []MenuEntry
}

// Menus are all menus of the site as defined in code. The renderer filters them for the
// viewer (PageData.MainMenu, AreaMenu, SideMenu): a link the viewer may not open is not in
// the template data at all, so no template – including one from a theme – has to repeat
// the permission rules, and none can get them wrong.
type Menus struct {
	// Main are the public sections in the main menu (News, Events …).
	Main []MenuEntry
	// Areas are the links to the areas behind permissions (Verwaltung, Admin), placed
	// after the main menu.
	Areas []MenuEntry
	// Side are the side menus of the areas; the key is the PageData.MenuItem of the
	// area ("admin", "management").
	Side map[string][]MenuSection
}

// MenuLink is a link of a menu as the template sees it: already filtered for the viewer.
type MenuLink struct {
	Name      string
	Label     string
	URL       string
	IsCurrent bool // the page belongs to this link (aria-current="page")
}

// MenuGroup is a group of a side menu as the template sees it; groups without a
// visible link are left out.
type MenuGroup struct {
	Heading string
	Links   []MenuLink
}

// IsVisibleTo reports whether the entry shows for the viewer (nil = not logged in). The start route of the
// management area (internal/management) picks its target with it, so it only forwards to a page of the menu.
func (entry MenuEntry) IsVisibleTo(viewer *Viewer) bool {
	if entry.IsForAdministrators && (viewer == nil || !viewer.currentUser.IsSuperuser()) {
		return false
	}
	for _, permission := range entry.RequiresAll {
		if !viewer.Can(permission) {
			return false
		}
	}
	if len(entry.RequiresAny) == 0 {
		return true
	}
	for _, permission := range entry.RequiresAny {
		if viewer.Can(permission) {
			return true
		}
	}
	return false
}

// visibleMenuLinks returns the entries the viewer may see as links; currentName marks
// the current one.
func visibleMenuLinks(entries []MenuEntry, viewer *Viewer, currentName string) []MenuLink {
	var links []MenuLink
	for _, entry := range entries {
		if entry.IsVisibleTo(viewer) {
			links = append(links, MenuLink{Name: entry.Name, Label: entry.Label, URL: entry.URL,
				IsCurrent: currentName != "" && entry.Name == currentName})
		}
	}
	return links
}

// visibleMenuGroups returns the sections of a side menu with the links the viewer may
// see; sections without a visible link are left out.
func visibleMenuGroups(sections []MenuSection, viewer *Viewer, currentName string) []MenuGroup {
	var groups []MenuGroup
	for _, section := range sections {
		if links := visibleMenuLinks(section.Entries, viewer, currentName); len(links) > 0 {
			groups = append(groups, MenuGroup{Heading: section.Heading, Links: links})
		}
	}
	return groups
}
