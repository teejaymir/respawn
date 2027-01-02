// Database access: which accounts get into the admin or the management area, and what is known here about their second factor.

package auth

import (
	"context"

	"respawn/internal/database"
)

// AreaAccount is an account with access to the admin or the management area, for the page that turns the second factor on for them. That page only
// counts, so there is no name here. It says nothing about codes in Keycloak, only Keycloak knows those.
type AreaAccount struct {
	ID              int64
	IsActive        bool
	IsFirstAdmin    bool
	KeycloakSubject string // empty = not linked
	// CanEnterAdmin and CanEnterManagement: the roles permit the area. A locked account (IsActive) gets in nowhere all the same.
	CanEnterAdmin      bool
	CanEnterManagement bool
	HasOwnCode         bool // a one-time code is set up in Respawn
	// HasKeycloakProof: a session that is still valid was proven by a code from Keycloak.
	HasKeycloakProof bool
}

// ListAreaAccounts returns the accounts whose roles permit the admin or the management area, active ones first, and how many there are. More than
// limit are left out.
func (s *Store) ListAreaAccounts(ctx context.Context, limit int) ([]AreaAccount, int, error) {
	rows, err := s.db.Query(ctx, `
		SELECT u.id, u.is_active, u.is_first_admin, coalesce(u.keycloak_subject, '') AS keycloak_subject,
			access.can_enter_admin, access.can_enter_management,
			EXISTS (SELECT 1 FROM user_second_factors WHERE user_id = u.id) AS has_own_code,
			EXISTS (SELECT 1 FROM sessions WHERE user_id = u.id AND second_factor = $3 AND expires_at > now()) AS has_keycloak_proof,
			count(*) OVER () AS total
		FROM users u
		JOIN (SELECT ur.user_id,
				bool_or(r.is_superuser OR coalesce(rp.permission = $1, false)) AS can_enter_admin,
				bool_or(r.is_superuser OR coalesce(rp.permission = $2, false)) AS can_enter_management
			FROM user_roles ur
			JOIN roles r ON r.id = ur.role_id
			LEFT JOIN role_permissions rp ON rp.role_id = r.id
			GROUP BY ur.user_id) access ON access.user_id = u.id
		WHERE access.can_enter_admin OR access.can_enter_management
		ORDER BY u.is_active DESC, u.id
		LIMIT $4`, PermAdminAccess, PermManagementAccess, factorKindKeycloak, limit)
	if err != nil {
		return nil, 0, err
	}
	return database.CollectRowsWithTotal[AreaAccount](rows)
}
