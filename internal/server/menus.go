package server

import (
	"slices"

	"respawn/internal/articles"
	"respawn/internal/auth"
	"respawn/internal/circulars"
	"respawn/internal/discord"
	"respawn/internal/events"
	"respawn/internal/gallery"
	"respawn/internal/keycloak"
	"respawn/internal/locations"
	"respawn/internal/mail"
	"respawn/internal/media"
	"respawn/internal/messages"
	"respawn/internal/news"
	"respawn/internal/paypal"
	"respawn/internal/security"
	"respawn/internal/site"
	"respawn/internal/sponsors"
	"respawn/internal/support"
	"respawn/internal/team"
	"respawn/internal/tournaments"
	"respawn/internal/webpush"
	"respawn/web"
)

// ---------- Menus ----------

// Menus returns the menus of the site: the main menu, the links to the areas and the side
// menus of the admin and management areas. Each link names the permissions its route checks;
// the renderer leaves out what the viewer may not open, so the templates only print lists
// (web.Menus).
func Menus() web.Menus {
	return web.Menus{
		Main: []web.MenuEntry{
			{Name: "news", Label: messages.Text("menu.news"), URL: "/news"},
			{Name: "events", Label: messages.Text("menu.events"), URL: "/events"},
			{Name: "gallery", Label: messages.Text("menu.gallery"), URL: "/gallery"},
			{Name: "team", Label: messages.Text("menu.team"), URL: "/team"},
		},
		Areas: []web.MenuEntry{
			{Name: "management", Label: messages.Text("menu.management"), URL: "/management",
				RequiresAll: []auth.Permission{auth.PermManagementAccess}, RequiresAny: managementPermissions()},
			{Name: "admin", Label: messages.Text("menu.admin"), URL: "/admin",
				RequiresAll: []auth.Permission{auth.PermAdminAccess}},
		},
		Side: map[string][]web.MenuSection{
			"admin":      adminMenu(),
			"management": managementMenu(),
		},
	}
}

// adminMenu is the side menu of the admin area: content, accounts and system settings.
// The overview needs no permission of its own, admin.access is checked by every admin route.
func adminMenu() []web.MenuSection {
	return []web.MenuSection{
		{Heading: messages.Text("menu.admin_group_content"), Entries: []web.MenuEntry{
			{Name: "dashboard", Label: messages.Text("menu.admin_dashboard"), URL: "/admin"},
			{Name: "articles", Label: messages.Text("menu.admin_articles"), URL: "/admin/articles",
				RequiresAll: []auth.Permission{articles.PermEdit}},
			{Name: "gallery", Label: messages.Text("menu.admin_gallery"), URL: "/admin/gallery",
				RequiresAll: []auth.Permission{gallery.PermManage}},
			{Name: "media", Label: messages.Text("menu.admin_media"), URL: "/admin/media",
				RequiresAll: []auth.Permission{media.PermView}},
			{Name: "team", Label: messages.Text("menu.admin_team"), URL: "/admin/team",
				RequiresAll: []auth.Permission{team.PermManage}},
		}},
		{Heading: messages.Text("menu.admin_group_accounts"), Entries: []web.MenuEntry{
			{Name: "users", Label: messages.Text("menu.admin_users"), URL: "/admin/users",
				RequiresAll: []auth.Permission{auth.PermUsersView}},
			{Name: "roles", Label: messages.Text("menu.admin_roles"), URL: "/admin/roles",
				RequiresAll: []auth.Permission{auth.PermRolesManage}},
		}},
		{Heading: messages.Text("menu.admin_group_system"), Entries: []web.MenuEntry{
			{Name: "appearance", Label: messages.Text("menu.admin_appearance"), URL: "/admin/settings/appearance",
				RequiresAll: []auth.Permission{site.PermManage}},
			{Name: "mail", Label: messages.Text("menu.admin_mail"), URL: "/admin/settings/mail",
				RequiresAll: []auth.Permission{mail.PermManage}},
			{Name: "push", Label: messages.Text("menu.admin_push"), URL: "/admin/settings/push",
				RequiresAll: []auth.Permission{webpush.PermManage}},
			{Name: "paypal", Label: messages.Text("menu.admin_paypal"), URL: "/admin/settings/paypal",
				RequiresAll: []auth.Permission{paypal.PermManage}},
			{Name: "discord", Label: messages.Text("menu.admin_discord"), URL: "/admin/settings/discord",
				RequiresAll: []auth.Permission{discord.PermManage}},
			{Name: "keycloak", Label: messages.Text("menu.admin_keycloak"), URL: "/admin/settings/keycloak",
				RequiresAll: []auth.Permission{keycloak.PermManage}},
			{Name: "security", Label: messages.Text("menu.admin_security"), URL: "/admin/security",
				RequiresAll: []auth.Permission{security.PermManage}},
			{Name: "second-factor", Label: messages.Text("menu.admin_second_factor"), URL: "/admin/settings/second-factor",
				RequiresAll: []auth.Permission{security.PermManage}, IsForAdministrators: true},
			{Name: "agpl", Label: messages.Text("menu.admin_agpl"), URL: "/admin/settings/agpl",
				RequiresAll: []auth.Permission{site.PermManage}},
		}},
	}
}

// managementMenu is the side menu of the management area: one group without a heading,
// each link with the feature permissions its routes check. It is the only list of these pages:
// managementPages and managementPermissions are taken from it.
func managementMenu() []web.MenuSection {
	return []web.MenuSection{{Entries: []web.MenuEntry{
		{Name: "news", Label: messages.Text("menu.management_news"), URL: "/management/news",
			RequiresAny: []auth.Permission{news.PermCreate, news.PermEdit, news.PermDelete}},
		{Name: "circulars", Label: messages.Text("menu.management_circulars"), URL: "/management/circulars",
			RequiresAny: []auth.Permission{circulars.PermManage, circulars.PermSend}},
		{Name: "events", Label: messages.Text("menu.management_events"), URL: "/management/events",
			RequiresAll: []auth.Permission{events.PermManage}},
		{Name: "check-in", Label: messages.Text("menu.management_check_in"), URL: "/management/check-in",
			RequiresAll: []auth.Permission{events.PermCheckIn}},
		{Name: "tournaments", Label: messages.Text("menu.management_tournaments"), URL: "/management/tournament-templates",
			RequiresAll: []auth.Permission{tournaments.PermManage}},
		{Name: "locations", Label: messages.Text("menu.management_locations"), URL: "/management/locations",
			RequiresAll: []auth.Permission{locations.PermManage}},
		{Name: "support", Label: messages.Text("menu.management_support"), URL: "/management/support",
			RequiresAll: []auth.Permission{support.PermManage}},
		{Name: "sponsors", Label: messages.Text("menu.management_sponsors"), URL: "/management/sponsors",
			RequiresAll: []auth.Permission{sponsors.PermManage}},
	}}}
}

// managementPages are the entries of the management menu in their order, without the groups. GET /management
// forwards to the first one the user may open.
func managementPages() []web.MenuEntry {
	var pages []web.MenuEntry
	for _, section := range managementMenu() {
		pages = append(pages, section.Entries...)
	}
	return pages
}

// managementPermissions are the feature permissions of the management area, each once; the link
// "Verwaltung" shows with management.access and at least one of them. Each of them alone has to open a
// page, otherwise the link would lead to a 403 (TestManagementPermissions).
func managementPermissions() []auth.Permission {
	var permissions []auth.Permission
	for _, page := range managementPages() {
		for _, permission := range slices.Concat(page.RequiresAll, page.RequiresAny) {
			if !slices.Contains(permissions, permission) {
				permissions = append(permissions, permission)
			}
		}
	}
	return permissions
}
