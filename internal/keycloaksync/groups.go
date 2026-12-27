// The groups below the parent group (rules 1 and 5) and who belongs to them (rule 2).

package keycloaksync

import (
	"context"
	"errors"

	"respawn/internal/auth"
	"respawn/internal/keycloak"
	"respawn/internal/messages"
)

// ensureGroups creates, adopts, renames and deletes groups so that the parent group holds
// exactly one subgroup per role (rule 1), and stores the IDs. It returns all roles and the
// group ID per role ID (a role whose group could not be created is missing from the map).
// A single group Keycloak refuses is skipped (skipFailedEntry).
func (s *Service) ensureGroups(ctx context.Context, client *keycloak.Client, settings keycloak.Settings, report *Report) ([]auth.Role, map[int64]string, error) {
	roles, err := s.users.ListRoles(ctx)
	if err != nil {
		return nil, nil, err
	}

	// 1. Parent group and what is in it. Without that list nobody knows which groups are missing or stray, so nothing is
	//    created or deleted; the members go on with the groups known so far
	parentID, err := s.ensureParentGroup(ctx, client, settings, report)
	var children []keycloak.Group
	if err == nil {
		if children, err = client.ListChildGroups(ctx, parentID); err != nil {
			err = wrapUnavailable(err)
		}
	}
	if errors.Is(err, ErrUnavailable) {
		err = s.skipFailedEntry(ctx, client, report, parentGroupFailed(err))
		return roles, storedGroupIDs(roles), err
	}
	if err != nil {
		return nil, nil, err
	}

	// 2. Match the subgroups with the roles. Delete first, so that names of deleted groups are free for renames and new groups
	plan := planGroups(roles, children)
	if err := s.deleteStrayGroups(ctx, client, plan.groupsToDelete, report); err != nil {
		return nil, nil, err
	}
	groupIDs, err := s.adoptGroups(ctx, client, roles, plan.matches, report)
	if err != nil {
		return nil, nil, err
	}

	// 3. Missing groups
	var rolesWithoutGroup []auth.Role
	for _, role := range roles {
		if groupIDs[role.ID] == "" {
			rolesWithoutGroup = append(rolesWithoutGroup, role)
		}
	}
	return roles, groupIDs, s.createGroups(ctx, client, parentID, rolesWithoutGroup, groupIDs, report)
}

// parentGroupFailed describes that the parent group or the list of its subgroups could not be read or created.
func parentGroupFailed(err error) failedEntry {
	return failedEntry{err: err, logMessage: "preparing the groups failed",
		describeProblem: func() string { return messages.Text("keycloaksync.problem_groups_failed") }}
}

// roleGroupFailed describes that the group of a role could not be created or renamed.
func roleGroupFailed(err error, role auth.Role) failedEntry {
	return failedEntry{err: err, logMessage: "creating or renaming the group of a role failed", logAttributes: []any{"role", role.Name},
		describeProblem: func() string { return messages.TextWith("keycloaksync.problem_role_group_failed", role.Name) }}
}

// storedGroupIDs returns the group ID per role ID as stored in the database, without roles that have none.
func storedGroupIDs(roles []auth.Role) map[int64]string {
	groupIDs := map[int64]string{}
	for _, role := range roles {
		if role.KeycloakGroupID != "" {
			groupIDs[role.ID] = role.KeycloakGroupID
		}
	}
	return groupIDs
}

// deleteStrayGroups deletes the subgroups that belong to no role.
func (s *Service) deleteStrayGroups(ctx context.Context, client *keycloak.Client, strayGroups []keycloak.Group, report *Report) error {
	for _, strayGroup := range strayGroups {
		err := client.DeleteGroup(ctx, strayGroup.ID)
		if err == nil {
			report.GroupsDeleted++
			continue
		}
		if err := s.skipFailedEntry(ctx, client, report, failedEntry{
			err: err, logMessage: "deleting a group without role failed", logAttributes: []any{"group_id", strayGroup.ID},
			describeProblem: func() string { return messages.TextWith("keycloaksync.problem_stray_group", strayGroup.Name) },
		}); err != nil {
			return err
		}
	}
	return nil
}

// adoptGroups remembers the existing group of every role and renames it when its name differs. It returns the group ID per
// role ID. A group that cannot be renamed stays in use under its old name.
func (s *Service) adoptGroups(ctx context.Context, client *keycloak.Client, roles []auth.Role, matches map[int64]keycloak.Group, report *Report) (map[int64]string, error) {
	groupIDs := map[int64]string{}
	for _, role := range roles {
		match, hasMatch := matches[role.ID]
		if !hasMatch {
			continue
		}
		groupIDs[role.ID] = match.ID
		if match.Name != role.Name {
			err := client.RenameGroup(ctx, match.ID, role.Name)
			switch {
			case err == nil:
				report.GroupsRenamed++
			case errors.Is(err, keycloak.ErrGroupNameTaken):
				report.addProblem(messages.TextWith("keycloaksync.problem_group_name_taken", role.Name))
			default:
				if err := s.skipFailedEntry(ctx, client, report, roleGroupFailed(err, role)); err != nil {
					return nil, err
				}
			}
		}
		if err := s.storeGroupID(ctx, role, match.ID, report); err != nil {
			return nil, err
		}
	}
	return groupIDs, nil
}

// createGroups creates the group of every given role below the parent group and adds its ID to groupIDs. A role whose
// group cannot be created is left out.
func (s *Service) createGroups(ctx context.Context, client *keycloak.Client, parentID string, rolesWithoutGroup []auth.Role, groupIDs map[int64]string, report *Report) error {
	for _, role := range rolesWithoutGroup {
		groupID, err := client.CreateChildGroup(ctx, parentID, role.Name)
		if errors.Is(err, keycloak.ErrGroupNameTaken) {
			report.addProblem(messages.TextWith("keycloaksync.problem_group_name_taken", role.Name))
			continue
		}
		if err != nil {
			if err := s.skipFailedEntry(ctx, client, report, roleGroupFailed(err, role)); err != nil {
				return err
			}
			continue
		}
		report.GroupsCreated++
		groupIDs[role.ID] = groupID
		if err := s.storeGroupID(ctx, role, groupID, report); err != nil {
			return err
		}
	}
	return nil
}

// storeGroupID saves the group ID of a role if it differs from the stored one. A clash with
// another role (the same ID stored twice) cannot happen after planGroups, but is reported
// instead of aborting should it ever do.
func (s *Service) storeGroupID(ctx context.Context, role auth.Role, groupID string, report *Report) error {
	if role.KeycloakGroupID == groupID {
		return nil
	}
	err := s.users.SetRoleKeycloakGroupID(ctx, role.ID, groupID)
	if errors.Is(err, auth.ErrKeycloakGroupTaken) || errors.Is(err, auth.ErrNotFound) {
		report.addProblem(messages.TextWith("keycloaksync.problem_group_name_taken", role.Name))
		return nil
	}
	return err
}

// ensureParentGroup returns the ID of the parent group, creating it when needed. The group
// is found by its configured name first (a group that already has the name is adopted);
// if there is none but an ID is stored, the name was changed in the settings and the stored
// group is renamed; if that group is gone too, a new one is created. Failures of Keycloak are ErrUnavailable, database
// errors pass through.
func (s *Service) ensureParentGroup(ctx context.Context, client *keycloak.Client, settings keycloak.Settings, report *Report) (string, error) {
	found, err := client.FindTopLevelGroup(ctx, settings.GroupParentName)
	if err != nil {
		return "", wrapUnavailable(err)
	}
	if found != nil {
		return found.ID, s.storeParentID(ctx, settings, found.ID)
	}

	if settings.GroupParentID != "" {
		err := client.RenameGroup(ctx, settings.GroupParentID, settings.GroupParentName)
		if err == nil {
			report.GroupsRenamed++
			return settings.GroupParentID, nil
		}
		if !errors.Is(err, keycloak.ErrNotFound) {
			return "", wrapUnavailable(err)
		}
	}

	groupID, err := client.CreateTopLevelGroup(ctx, settings.GroupParentName)
	if err != nil {
		return "", wrapUnavailable(err)
	}
	report.GroupsCreated++
	return groupID, s.keycloak.SetGroupParentID(ctx, groupID)
}

// storeParentID saves the parent group ID if it differs from the stored one.
func (s *Service) storeParentID(ctx context.Context, settings keycloak.Settings, groupID string) error {
	if settings.GroupParentID == groupID {
		return nil
	}
	return s.keycloak.SetGroupParentID(ctx, groupID)
}

// groupPlan is the result of matching roles with the existing subgroups.
type groupPlan struct {
	matches        map[int64]keycloak.Group // role ID → its existing group
	groupsToDelete []keycloak.Group         // subgroups that belong to no role
}

// planGroups matches each role with a subgroup: first by the stored group ID, then – for
// roles without a usable ID – by exact name among the groups no role claims by ID. What is
// left over belongs to no role and is to be deleted. Pure function, no Keycloak calls.
func planGroups(roles []auth.Role, children []keycloak.Group) groupPlan {
	plan := groupPlan{matches: map[int64]keycloak.Group{}}
	taken := map[string]bool{}
	childByID := map[string]keycloak.Group{}
	for _, child := range children {
		childByID[child.ID] = child
	}

	// 1. By stored ID
	for _, role := range roles {
		if child, exists := childByID[role.KeycloakGroupID]; role.KeycloakGroupID != "" && exists {
			plan.matches[role.ID] = child
			taken[child.ID] = true
		}
	}
	// 2. By exact name, only groups that are still free
	for _, role := range roles {
		if _, hasMatch := plan.matches[role.ID]; hasMatch {
			continue
		}
		for _, child := range children {
			if !taken[child.ID] && child.Name == role.Name {
				plan.matches[role.ID] = child
				taken[child.ID] = true
				break
			}
		}
	}
	// 3. The rest belongs to nobody
	for _, child := range children {
		if !taken[child.ID] {
			plan.groupsToDelete = append(plan.groupsToDelete, child)
		}
	}
	return plan
}

// ensureMissingGroups returns the group ID per role ID as stored in the database and creates
// the groups of roles without one below the parent group (rule 1). A role missing from the map
// has no usable group for now: its name is already taken in Keycloak (the full run adopts that
// group by name) or Keycloak refused it.
func (s *Service) ensureMissingGroups(ctx context.Context, client *keycloak.Client, roles []auth.Role, report *Report) (map[int64]string, error) {
	groupIDs := storedGroupIDs(roles)
	var rolesWithoutGroup []auth.Role
	for _, role := range roles {
		if role.KeycloakGroupID == "" {
			rolesWithoutGroup = append(rolesWithoutGroup, role)
		}
	}
	if len(rolesWithoutGroup) == 0 {
		return groupIDs, nil
	}

	settings := s.keycloak.Current()
	parentID := settings.GroupParentID
	if parentID == "" {
		var err error
		parentID, err = s.ensureParentGroup(ctx, client, settings, report)
		if errors.Is(err, ErrUnavailable) {
			return groupIDs, s.skipFailedEntry(ctx, client, report, parentGroupFailed(err))
		}
		if err != nil {
			return nil, err
		}
	}
	return groupIDs, s.createGroups(ctx, client, parentID, rolesWithoutGroup, groupIDs, report)
}

// removeAllGroups deletes the parent group with all subgroups and forgets every stored
// group ID (rule 5). Account status stays as it is.
func (s *Service) removeAllGroups(ctx context.Context, client *keycloak.Client, settings keycloak.Settings, report *Report) error {
	roles, err := s.users.ListRoles(ctx)
	if err != nil {
		return err
	}
	if settings.GroupParentID != "" {
		if err := client.DeleteGroup(ctx, settings.GroupParentID); err != nil {
			return wrapUnavailable(err)
		}
		report.GroupsDeleted++
		for _, role := range roles {
			if role.KeycloakGroupID != "" {
				report.GroupsDeleted++
			}
		}
	}
	// Cleared even without a stored parent ID: a role group ID without parent is meaningless
	if err := s.users.ClearRoleKeycloakGroupIDs(ctx); err != nil {
		return err
	}
	if settings.GroupParentID != "" {
		return s.keycloak.SetGroupParentID(ctx, "")
	}
	return nil
}

// ---------- Members ----------

// syncMembers makes every role group contain exactly the wanted accounts (rule 2).
func (s *Service) syncMembers(ctx context.Context, client *keycloak.Client, roles []auth.Role, groupIDs map[int64]string, report *Report) error {
	wantedSubjects, err := s.users.ListSyncedRoleMembers(ctx)
	if err != nil {
		return err
	}
	for _, role := range roles {
		groupID := groupIDs[role.ID]
		if groupID == "" {
			continue
		}
		if err := s.syncGroupMembers(ctx, client, role, groupID, wantedSubjects[role.ID], report); err != nil {
			return err
		}
	}
	return nil
}

// syncGroupMembers makes the group of one role contain exactly the wanted subjects. A member Keycloak refuses to add or
// remove is skipped (skipFailedEntry), and so is the whole group if its members cannot be read.
func (s *Service) syncGroupMembers(ctx context.Context, client *keycloak.Client, role auth.Role, groupID string, wantedSubjects []string, report *Report) error {
	currentMembers, err := client.ListGroupMembers(ctx, groupID)
	if err != nil {
		return s.skipFailedEntry(ctx, client, report, failedEntry{
			err: err, logMessage: "reading the members of a group failed", logAttributes: []any{"role", role.Name},
			describeProblem: func() string { return messages.TextWith("keycloaksync.problem_members_unreadable", role.Name) }})
	}
	currentSubjects := make([]string, len(currentMembers))
	for index, member := range currentMembers {
		currentSubjects[index] = member.ID
	}
	subjectsToAdd, subjectsToRemove := diffMembers(wantedSubjects, currentSubjects)

	for _, subject := range subjectsToAdd {
		err := client.AddUserToGroup(ctx, subject, groupID)
		if errors.Is(err, keycloak.ErrNotFound) {
			continue // unknown subject: reported by the account step
		}
		if err == nil {
			report.MembersAdded++
			continue
		}
		if err := s.skipFailedEntry(ctx, client, report, s.membershipFailed(ctx, err, subject, role, true)); err != nil {
			return err
		}
	}
	for _, subject := range subjectsToRemove {
		err := client.RemoveUserFromGroup(ctx, subject, groupID)
		if err == nil {
			report.MembersRemoved++
			continue
		}
		if err := s.skipFailedEntry(ctx, client, report, s.membershipFailed(ctx, err, subject, role, false)); err != nil {
			return err
		}
	}
	return nil
}

// membershipFailed describes that a Keycloak user could not be added to (isAdding) or removed from the group of a role.
func (s *Service) membershipFailed(ctx context.Context, err error, subject string, role auth.Role, isAdding bool) failedEntry {
	return failedEntry{
		err: err, logMessage: "updating a group membership failed",
		logAttributes: []any{"subject", subject, "role", role.Name, "is_adding", isAdding},
		describeProblem: func() string {
			membership := map[string]string{"Account": s.describeSubject(ctx, subject), "RoleName": role.Name}
			if isAdding {
				return messages.TextWith("keycloaksync.problem_member_not_added", membership)
			}
			return messages.TextWith("keycloaksync.problem_member_not_removed", membership)
		}}
}

// diffMembers returns the subjects to add (wanted but not present) and to remove (present
// but not wanted). Order of the inputs is kept; duplicates are ignored.
func diffMembers(wanted, present []string) (toAdd, toRemove []string) {
	isPresent := make(map[string]bool, len(present))
	for _, subject := range present {
		isPresent[subject] = true
	}
	isWanted := make(map[string]bool, len(wanted))
	for _, subject := range wanted {
		if isWanted[subject] {
			continue
		}
		isWanted[subject] = true
		if !isPresent[subject] {
			toAdd = append(toAdd, subject)
		}
	}
	seen := map[string]bool{}
	for _, subject := range present {
		if !isWanted[subject] && !seen[subject] {
			seen[subject] = true
			toRemove = append(toRemove, subject)
		}
	}
	return toAdd, toRemove
}
