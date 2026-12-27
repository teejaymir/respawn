// Step 6 of Admin → Discord, the role mapping: saving it and creating a Discord role for a Respawn role. The
// rules are in roles.go.

package discord

import (
	"context"
	"errors"

	"respawn/internal/auth"
	"respawn/internal/detach"
	"respawn/web"
)

// markRoleMappingChanged marks the hook RoleMappingChanged as due after a saved change; the caller
// holds updateMutex and unlockUpdate fires the hook after the unlock. Every saved change counts, also
// one that dropped no Discord role: internal/discordsync then runs a full synchronisation.
func (s *Service) markRoleMappingChanged(removedDiscordRoleIDs []string) {
	s.dueHooks.isRoleMappingChanged = true
	s.dueHooks.removedDiscordRoleIDs = append(s.dueHooks.removedDiscordRoleIDs, removedDiscordRoleIDs...)
}

// ListRoleMappings returns all stored mappings.
func (s *Service) ListRoleMappings(ctx context.Context) ([]RoleMapping, error) {
	return s.store.ListRoleMappings(ctx)
}

// DiscordRoleIDForRole returns the Discord role a Respawn role is mapped to ("" = none, also
// from a nil service). internal/admin asks before deleting a role, because the cascade
// removes the mapping and internal/discordsync must still take the Discord role away.
func (s *Service) DiscordRoleIDForRole(ctx context.Context, roleID int64) (string, error) {
	if s == nil {
		return "", nil
	}
	return s.store.DiscordRoleIDForRole(ctx, roleID)
}

// UpdateRoleMappings is step 6: it stores the chosen Discord role per Respawn role. Entries for role
// IDs Respawn does not have are ignored. Each chosen Discord role must be assignable on the stored
// server as Discord lists it right now (not @everyone, not managed), otherwise web.FieldErrors on that
// role's field. A new mapping to a Discord role with administrative permissions needs a Respawn
// administrator as actor, otherwise ErrAdministrativeRoleRestricted and nothing is saved. Without a
// server: ErrNotConfigured.
func (s *Service) UpdateRoleMappings(ctx context.Context, actor *auth.CurrentUser, input RoleMappingInput) error {
	s.updateMutex.Lock()
	defer s.unlockUpdate(ctx)

	// 1. Only a stored server can be asked
	input.Normalize()
	settings := s.Current()
	if settings.GuildID == "" {
		return ErrNotConfigured
	}
	client, err := s.Client()
	if err != nil {
		return err
	}
	guildRoles, err := client.GuildRoles(ctx, settings.GuildID)
	if err != nil {
		return err
	}
	assignableRoles := AssignableDiscordRoles(guildRoles, settings.GuildID)

	// 2. Check every chosen role of a Respawn role that exists
	respawnRoles, err := s.accounts.ListRoles(ctx)
	if err != nil {
		return err
	}
	if fieldErrors := input.validate(respawnRoles, assignableRoles); len(fieldErrors) > 0 {
		return fieldErrors
	}

	// 3. Discord roles that manage the server: only administrators hand them out
	stored, err := s.store.ListRoleMappings(ctx)
	if err != nil {
		return err
	}
	mappings := input.applyTo(stored, respawnRoles)
	if !actor.IsSuperuser() && addsAdministrativeMapping(stored, mappings, assignableRoles) {
		return ErrAdministrativeRoleRestricted
	}

	// 4. Save and mark the hook, even if the request ends meanwhile: if it were gone while PostgreSQL commits, the
	//    mapping would be saved and RoleMappingChanged stay out
	saveContext, cancel := detach.FromRequest(ctx, saveTimeout)
	defer cancel()
	removed, err := s.store.SaveRoleMappings(saveContext, mappings)
	if err != nil {
		return err
	}
	s.logChange(actor, "discord role mapping saved", "mappings", mappings)
	s.markRoleMappingChanged(removed)
	return nil
}

// CreateDiscordRole creates a Discord role named like the Respawn role (cut to Discord's
// 100 characters) on the stored server, maps the Respawn role to it and returns the name of the Respawn
// role. auth.ErrNotFound if there is no such role; if it was deleted while Discord created its role,
// that one stays on the server and the log names it. The role must not be mapped yet
// (ErrRoleAlreadyMapped). Without a server: ErrNotConfigured; the bot without Manage Roles: ErrForbidden.
func (s *Service) CreateDiscordRole(ctx context.Context, actor *auth.CurrentUser, roleID int64) (roleName string, err error) {
	s.updateMutex.Lock()
	defer s.unlockUpdate(ctx)

	// 1. Preconditions
	settings := s.Current()
	if settings.GuildID == "" {
		return "", ErrNotConfigured
	}
	client, err := s.Client()
	if err != nil {
		return "", err
	}
	role, err := s.accounts.GetRole(ctx, roleID)
	if err != nil {
		return "", err
	}
	mappedDiscordRoleID, err := s.store.DiscordRoleIDForRole(ctx, role.ID)
	if err != nil {
		return "", err
	}
	if mappedDiscordRoleID != "" {
		return "", ErrRoleAlreadyMapped
	}

	// 2. Create in Discord, then map. The role exists there from now on, so the end of the request does not stop
	//    the mapping: the role would stay behind unused. An end before Discord has answered still can leave one,
	//    then Respawn does not know its ID
	discordRole, err := client.CreateGuildRole(ctx, settings.GuildID, web.TruncateRunes(role.Name, maxDiscordRoleNameLength))
	if err != nil {
		return "", err
	}
	saveContext, cancel := detach.FromRequest(ctx, saveTimeout)
	defer cancel()
	removed, err := s.store.SetRoleMapping(saveContext, role.ID, discordRole.ID)
	if errors.Is(err, auth.ErrNotFound) {
		s.log.Warn("discord role created for a role that was deleted meanwhile, delete it in discord by hand",
			"role_id", role.ID, "discord_role_id", discordRole.ID)
	}
	if err != nil {
		return "", err
	}
	s.logChange(actor, "discord role created", "role_id", role.ID, "discord_role_id", discordRole.ID)
	s.markRoleMappingChanged(removed)
	return role.Name, nil
}
