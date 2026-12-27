// Roles: reading, creating, saving and deleting them, and telling Keycloak and Discord.

package admin

import (
	"context"
	"errors"
	"net/http"
	"time"

	"respawn/internal/auth"
	"respawn/internal/messages"
	"respawn/web"
)

// RoleForm is the submitted role form. What the acting account may not change is ignored (applyRoleForm).
type RoleForm struct {
	Name, Description, Color string
	IsDefault, IsTeam        bool
	Permissions              map[auth.Permission]bool // the ticked permissions
}

// ListRoles returns all roles with the number of their permissions and accounts.
func (s *Service) ListRoles(ctx context.Context) ([]auth.Role, error) {
	return s.accounts.ListRoles(ctx)
}

// GetRole returns a role; auth.ErrNotFound if it does not exist.
func (s *Service) GetRole(ctx context.Context, roleID int64) (auth.Role, error) {
	return s.accounts.GetRole(ctx, roleID)
}

// CreateRole creates a role and its group in Keycloak. Permissions the acting account does not hold itself are
// left out, and only administrators create team roles (applyRoleForm). An invalid, taken or reserved name
// (checkRoleName) comes back as web.FieldErrors. The route checks roles.manage.
func (s *Service) CreateRole(ctx context.Context, actor *auth.CurrentUser, form RoleForm) (auth.Role, error) {
	input := applyRoleForm(actor, auth.Role{}, form)
	if fieldErrors := input.Validate(); len(fieldErrors) > 0 {
		return auth.Role{}, web.FieldErrors(fieldErrors)
	}
	if err := checkRoleName(actor, auth.Role{}, input.Name); err != nil {
		return auth.Role{}, err
	}
	role, err := s.accounts.CreateRole(ctx, input)
	if err != nil {
		return auth.Role{}, translateRoleError(err)
	}
	s.logRoleSaved(actor, "role created", role.ID, input)
	s.keycloakSync.SyncRole(ctx, role.ID) // best effort, after the local save
	return role, nil
}

// UpdateRole saves the form of a role and returns the role afterwards. A role with permissions the acting account
// does not hold itself (the administrator role for non-administrators) is refused with 403; of any other role,
// what the acting account may not change keeps its state (applyRoleForm). loadedUpdatedAt is updated_at of the
// role as the form was loaded: auth.ErrChanged if somebody has saved it since then. An invalid, taken or reserved
// name (checkRoleName) comes back as web.FieldErrors. The route checks roles.manage.
func (s *Service) UpdateRole(ctx context.Context, actor *auth.CurrentUser, roleID int64, form RoleForm,
	loadedUpdatedAt time.Time) (auth.Role, error) {
	// 1. May the role be changed, and what of it?
	role, err := s.accounts.GetRole(ctx, roleID)
	if err != nil {
		return auth.Role{}, err
	}
	if err := checkRoleUpdate(actor, role); err != nil {
		return auth.Role{}, err
	}
	input := applyRoleForm(actor, role, form)
	if fieldErrors := input.Validate(); len(fieldErrors) > 0 {
		return auth.Role{}, web.FieldErrors(fieldErrors)
	}
	if err := checkRoleName(actor, role, input.Name); err != nil {
		return auth.Role{}, err
	}

	// 2. Save it, then tell Keycloak (best effort)
	savedRole, err := s.accounts.UpdateRole(ctx, role.ID, loadedUpdatedAt, input)
	if err != nil {
		return auth.Role{}, translateRoleError(err)
	}
	s.logRoleSaved(actor, "role saved", role.ID, input)
	s.keycloakSync.SyncRole(ctx, role.ID)
	if role.IsTeam != input.IsTeam {
		s.syncTeamMembershipOfRole(ctx, role.ID)
	}

	// 3. The synchronisation may have created the Keycloak group. If the role was deleted by now, the saved state
	// is the answer: the change itself did succeed
	if synchronizedRole, err := s.accounts.GetRole(ctx, role.ID); err == nil {
		savedRole = synchronizedRole
	}
	return savedRole, nil
}

// DeleteRole deletes a role and returns it; it is removed from all accounts. System roles (409) and roles with
// foreign permissions (403) are protected, team roles belong to administrators (403). The log names who deleted
// it: its holders may lose their Keycloak account. The route checks roles.manage.
func (s *Service) DeleteRole(ctx context.Context, actor *auth.CurrentUser, roleID int64) (auth.Role, error) {
	// 1. May it be deleted?
	role, err := s.accounts.GetRole(ctx, roleID)
	if err != nil {
		return auth.Role{}, err
	}
	if err := checkRoleDeletion(actor, role); err != nil {
		return auth.Role{}, err
	}

	// 2. Delete it. The Discord role is read before: the cascade removes the mapping
	discordRoleID, err := s.discord.DiscordRoleIDForRole(ctx, role.ID)
	if err != nil {
		return auth.Role{}, err
	}
	deletedRole, formerHolderIDs, err := s.accounts.DeleteRole(ctx, role.ID)
	if errors.Is(err, auth.ErrSystemRole) {
		return auth.Role{}, &web.UserError{Status: http.StatusConflict, Message: messages.Text("admin.role_system_undeletable")}
	}
	if err != nil {
		return auth.Role{}, err
	}
	s.log.Info("role deleted", append(actor.LogAttributes(), "role_id", deletedRole.ID, "is_team", deletedRole.IsTeam)...)

	// 3. Take the group and the Discord role away
	s.keycloakSync.RemoveRoleGroup(ctx, deletedRole.KeycloakGroupID)
	if deletedRole.IsTeam {
		// Whoever held a team role may leave the team with it
		s.keycloakSync.SyncTeamMembership(ctx, formerHolderIDs)
	}
	s.discordSync.HandleRoleDeleted(ctx, discordRoleID)
	return deletedRole, nil
}

// syncTeamMembershipOfRole links or releases the holders of a role in Keycloak after the role
// gained or lost the property "team". Best effort after the local save: a failure is only
// logged, the periodic synchronisation repairs it.
func (s *Service) syncTeamMembershipOfRole(ctx context.Context, roleID int64) {
	holderIDs, err := s.accounts.ListUserIDsWithRole(ctx, roleID)
	if err != nil {
		s.log.Warn("listing the holders of a role failed", "role_id", roleID, "error", err)
		return
	}
	s.keycloakSync.SyncTeamMembership(ctx, holderIDs)
}

// logRoleSaved writes who created or changed a role and whether it is a team or default role
// afterwards – the two properties that give accounts access without anybody assigning a role.
func (s *Service) logRoleSaved(actor *auth.CurrentUser, logMessage string, roleID int64, input auth.RoleInput) {
	s.log.Info(logMessage, append(actor.LogAttributes(), "role_id", roleID, "is_team", input.IsTeam, "is_default", input.IsDefault)...)
}

// translateRoleError turns a taken role name into a message at the field; other errors stay as they are.
func translateRoleError(err error) error {
	if errors.Is(err, auth.ErrRoleNameTaken) {
		return web.FieldErrors{"name": messages.Text("admin.role_name_taken")}
	}
	return err
}
