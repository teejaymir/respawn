// Bulk transfer between Respawn and Keycloak: move the local accounts of team members into Keycloak,
// take over the team accounts of Keycloak, and delete local password copies. Started by administrators
// from Admin → Keycloak (transfer_handler.go); the single-user path stays the login rule.

package credentials

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"respawn/internal/auth"
	"respawn/internal/keycloak"
	"respawn/internal/keycloaksync"
	"respawn/internal/messages"
)

// ---------- Report ----------

// maxReportedAddresses caps the address lists of a report so the page stays readable.
const maxReportedAddresses = 50

// importPageSize is how many Keycloak users are fetched per request when importing.
const importPageSize = 100

// serviceAccountPrefix starts the user name of the service-account users Keycloak creates
// for clients; they are no people and never get a Respawn account.
const serviceAccountPrefix = "service-account-"

// TransferReport counts what a transfer or import did; the e-mail lists are capped
// (maxReportedAddresses) so the page stays readable. Each list entry is the e-mail address
// followed by a short reason in the user interface language.
type TransferReport struct {
	Created, Linked, Skipped int
	// WithoutAccount counts the Keycloak users the import left without a Respawn account because
	// they would not belong to the team. Only a number: in a realm full of participants a list
	// would bury the addresses that need attention.
	WithoutAccount   int
	SkippedAddresses []string
	FailureList
}

// CopiesReport counts what deleting the local password copies did. Kept are the accounts without a password in Keycloak;
// a failed account keeps its copy as well.
type CopiesReport struct {
	Cleared, Kept int
	FailureList
}

// FailureList is the part of a report about the accounts that ended with an error, each with address and reason
// (capped like the other lists).
type FailureList struct {
	Failed          int
	FailedAddresses []string
}

// Reasons why an account was skipped or failed; resolved to text in addAddress.
const (
	reasonUnverified    = "unverified"
	reasonUnconfirmed   = "unconfirmed"
	reasonSubjectTaken  = "subject_taken"
	reasonEmailTaken    = "email_taken"
	reasonSubjectDiffer = "subject_differs"
	reasonLocked        = "locked"
	reasonEmailChanged  = "email_changed"
	reasonNameRefused   = "name_refused"
	reasonFailed        = "failed"
)

// reasonText returns the interface text for a reason. Keys stay string literals so the
// message key test can find them.
func reasonText(reason string) string {
	switch reason {
	case reasonUnverified:
		return messages.Text("keycloak.transfer_reason_unverified")
	case reasonUnconfirmed:
		return messages.Text("keycloak.transfer_reason_unconfirmed")
	case reasonSubjectTaken:
		return messages.Text("keycloak.transfer_reason_subject_taken")
	case reasonEmailTaken:
		return messages.Text("keycloak.transfer_reason_email_taken")
	case reasonSubjectDiffer:
		return messages.Text("keycloak.transfer_reason_subject_differs")
	case reasonLocked:
		return messages.Text("keycloak.transfer_reason_locked")
	case reasonEmailChanged:
		return messages.Text("keycloak.transfer_reason_email_changed")
	case reasonNameRefused:
		return messages.Text("keycloak.transfer_reason_name_refused")
	}
	return messages.Text("keycloak.transfer_reason_failed")
}

// skip counts a skipped account and remembers its address (capped).
func (report *TransferReport) skip(email, reason string) {
	report.Skipped++
	if len(report.SkippedAddresses) < maxReportedAddresses {
		report.SkippedAddresses = append(report.SkippedAddresses, email+" – "+reasonText(reason))
	}
}

// fail counts a failed account and remembers its address (capped).
func (list *FailureList) fail(email string) {
	list.Failed++
	if len(list.FailedAddresses) < maxReportedAddresses {
		list.FailedAddresses = append(list.FailedAddresses, email+" – "+reasonText(reasonFailed))
	}
}

// ---------- One account fails ----------

// bulkRun is what a bulk action carries from one account to the next.
type bulkRun struct {
	client *keycloak.Client
	outage keycloak.OutageCheck
}

// skipFailedAccount decides what follows after a request to Keycloak failed for one account: nil means that it is in failures
// and in the log and the next one can go on, so one account that always fails does not hold up all others. The error of ctx
// means that the action was cancelled, ErrUnavailable that Keycloak as a whole has failed; that account does not
// count as failed, because the reason is not its own. logMessage names the action.
func (s *Service) skipFailedAccount(ctx context.Context, run *bulkRun, failures *FailureList, user auth.User, err error, logMessage string) error {
	isOutage := run.outage.IsOutage(ctx, run.client, err)
	// Only now, because the action may be cancelled during the question, too
	if ctx.Err() != nil {
		return ctx.Err()
	}
	s.log.Warn(logMessage, "user_id", user.ID, "error", err)
	if isOutage {
		return ErrUnavailable
	}
	failures.fail(user.Email)
	return nil
}

// ---------- Local accounts → Keycloak ----------

// TransferToKeycloak gives every unlinked team member (auth.User.BelongsInKeycloak, so never
// the first administrator) a Keycloak account without password, or links it to the existing
// Keycloak account with the same e-mail address if it is verified in Keycloak and confirmed in
// Respawn. Everybody else is left alone. The local password stays; it moves to Keycloak at the next
// login (login rule, step 3c). ErrUnavailable if Keycloak cannot be used – nothing is
// changed then. A cancelled context stops the loop and returns its error with the partial report.
// The log names actor and the counts, also of a run that stopped halfway.
func (s *Service) TransferToKeycloak(ctx context.Context, actor *auth.CurrentUser) (TransferReport, error) {
	var report TransferReport

	// 1. Preconditions
	if !s.keycloak.IsEnabled() {
		return report, ErrUnavailable
	}
	client, err := s.keycloakClient(ctx)
	if err != nil {
		return report, err
	}
	unlinkedMembers, err := s.users.ListUnlinkedTeamMembers(ctx)
	if err != nil {
		return report, err
	}

	// 2. Transfer; what happened until an abort is logged as well
	err = s.transferUsers(ctx, &bulkRun{client: client}, unlinkedMembers, &report)
	s.log.Info("users transferred to keycloak", append(actor.LogAttributes(), "created", report.Created, "linked", report.Linked,
		"skipped", report.Skipped, "failed", report.Failed, "is_complete", err == nil)...)
	if err != nil {
		return report, err
	}
	s.synchronizeAfterTransfer(ctx)
	return report, nil
}

// transferUsers transfers one account after the other; a failure of one never stops the others. Only a cancelled
// context and an unreachable Keycloak (ErrUnavailable) end the loop early.
func (s *Service) transferUsers(ctx context.Context, run *bulkRun, users []auth.User, report *TransferReport) error {
	for _, user := range users {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := s.transferUser(ctx, run, user, report); err != nil {
			return err
		}
	}
	return nil
}

// synchronizeAfterTransfer runs one full account synchronisation so that freshly linked
// accounts get their groups and status at once instead of at the next tick. A failure is
// only a warning: the transfer report stays as it is and the ticker repeats the run.
func (s *Service) synchronizeAfterTransfer(ctx context.Context) {
	if _, err := s.sync.Synchronize(ctx); err != nil {
		s.log.Warn("keycloak sync after the transfer failed", "error", err)
	}
}

// transferUser handles one local account of TransferToKeycloak and updates the report; the
// linking rules are keycloaksync.LinkTeamMember. An error ends the transfer (skipFailedAccount).
func (s *Service) transferUser(ctx context.Context, run *bulkRun, user auth.User, report *TransferReport) error {
	result, err := keycloaksync.LinkTeamMember(ctx, s.users, run.client, user, s.log)
	if err != nil {
		return s.skipFailedAccount(ctx, run, &report.FailureList, user, err, "keycloak transfer: linking failed")
	}
	report.countLinkResult(user.Email, result)
	return nil
}

// countLinkResult adds the outcome of a link attempt to the report. An account that did not need
// the link any more (linked or out of the team meanwhile) is not counted.
func (report *TransferReport) countLinkResult(email string, result keycloaksync.LinkResult) {
	switch result {
	case keycloaksync.LinkCreated:
		report.Created++
	case keycloaksync.LinkAdopted:
		report.Linked++
	case keycloaksync.LinkRefusedUnverified:
		report.skip(email, reasonUnverified)
	case keycloaksync.LinkRefusedUnconfirmed:
		report.skip(email, reasonUnconfirmed)
	case keycloaksync.LinkRefusedSubjectTaken:
		report.skip(email, reasonSubjectTaken)
	case keycloaksync.LinkRefusedLocked:
		report.skip(email, reasonLocked)
	case keycloaksync.LinkRefusedEmailChanged:
		report.skip(email, reasonEmailChanged)
	case keycloaksync.LinkRefusedName:
		report.skip(email, reasonNameRefused)
	}
}

// ---------- Keycloak → Respawn ----------

// ImportFromKeycloak takes over the Keycloak users that belong to the team. An existing account
// of a team member with the same e-mail address (verified in Keycloak, confirmed in Respawn) is
// linked, with or without local password. A Keycloak user without Respawn account gets one only
// if a default role is a team role: linked, with an incomplete profile and no password.
// Otherwise nothing is created and the user is only counted (WithoutAccount) – such people get
// their account at their first login if the settings allow unknown users, or register
// themselves. No passwords move. Users already linked, existing accounts without a team role
// (they stay local), service accounts and users without e-mail address are not counted.
// The log names actor and the counts, also of a run that stopped halfway.
func (s *Service) ImportFromKeycloak(ctx context.Context, actor *auth.CurrentUser) (TransferReport, error) {
	var report TransferReport

	// 1. Preconditions. Whether new accounts would belong to the team is the same for every
	// user, so it is asked once
	if !s.keycloak.IsEnabled() {
		return report, ErrUnavailable
	}
	client, err := s.keycloakClient(ctx)
	if err != nil {
		return report, err
	}
	_, isNewAccountTeamMember, err := s.loadDefaultRoles(ctx)
	if err != nil {
		return report, err
	}

	// 2. Import; what happened until an abort is logged as well
	err = s.importUsers(ctx, &bulkRun{client: client}, isNewAccountTeamMember, &report)
	s.log.Info("users imported from keycloak", append(actor.LogAttributes(), "created", report.Created, "linked", report.Linked,
		"skipped", report.Skipped, "failed", report.Failed, "without_account", report.WithoutAccount, "is_complete", err == nil)...)
	if err != nil {
		return report, err
	}
	s.synchronizeAfterTransfer(ctx)
	return report, nil
}

// importUsers pages through the realm until a page is shorter than requested; a failure of one user never stops the
// others. A cancelled context and an unreachable Keycloak (ErrUnavailable) end it early.
func (s *Service) importUsers(ctx context.Context, run *bulkRun, isNewAccountTeamMember bool, report *TransferReport) error {
	for first := 0; ; first += importPageSize {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		page, err := run.client.ListUsers(ctx, first, importPageSize)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			s.log.Warn("keycloak import: listing users failed", "error", err)
			return ErrUnavailable
		}
		for _, keycloakUser := range page {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err := s.importUser(ctx, run, keycloakUser, isNewAccountTeamMember, report); err != nil {
				return err
			}
		}
		if len(page) < importPageSize {
			return nil
		}
	}
}

// importUser handles one Keycloak user of ImportFromKeycloak and updates the report. An error ends the import
// (skipFailedAccount). isNewAccountTeamMember says whether an account created now would belong to the team.
func (s *Service) importUser(ctx context.Context, run *bulkRun, keycloakUser keycloak.AdminUser, isNewAccountTeamMember bool, report *TransferReport) error {
	// 1. Not a person, or nothing to match on
	email := strings.TrimSpace(keycloakUser.Email)
	if strings.HasPrefix(keycloakUser.Username, serviceAccountPrefix) || email == "" {
		return nil
	}

	// 2. Already linked: nothing to do
	_, err := s.users.FindUserByKeycloakSubject(ctx, keycloakUser.ID)
	if err == nil {
		return nil
	}
	if !errors.Is(err, auth.ErrNotFound) {
		s.log.Warn("keycloak import: lookup failed", "subject", keycloakUser.ID, "error", err)
		report.fail(email)
		return nil
	}

	// 3. An account with this address is linked, one without is created – if it is for the team
	existingUser, err := s.users.FindUserByEmail(ctx, email)
	switch {
	case err == nil:
		return s.linkImportedUser(ctx, run, existingUser, keycloakUser, report)
	case !errors.Is(err, auth.ErrNotFound):
		s.log.Warn("keycloak import: lookup failed", "subject", keycloakUser.ID, "error", err)
		report.fail(email)
	case !isNewAccountTeamMember:
		report.WithoutAccount++
	case !keycloakUser.IsEmailVerified:
		// A linked account needs a proven address
		report.skip(email, reasonUnverified)
	default:
		s.createImportedUser(ctx, keycloakUser, email, report)
	}
	return nil
}

// linkImportedUser links an existing account to a Keycloak user of the import if it belongs
// in Keycloak. An error ends the import (skipFailedAccount).
func (s *Service) linkImportedUser(ctx context.Context, run *bulkRun, user auth.User, keycloakUser keycloak.AdminUser, report *TransferReport) error {
	if user.IsFirstAdmin || user.KeycloakSubject != "" {
		// The first administrator stays local; a linked account belongs to another Keycloak user
		report.skip(user.Email, reasonSubjectDiffer)
		return nil
	}
	if !user.BelongsInKeycloak() {
		// Stays local: nothing to do and nothing to report
		return nil
	}
	// Same rules as for the transfer (verified in Keycloak, confirmed in Respawn)
	result, err := keycloaksync.LinkExistingAccount(ctx, s.users, run.client, user, keycloakUser, s.log)
	if err != nil {
		return s.skipFailedAccount(ctx, run, &report.FailureList, user, err, "keycloak import: linking failed")
	}
	report.countLinkResult(user.Email, result)
	return nil
}

// createImportedUser creates the Respawn account of a Keycloak user with a verified address
// that belongs to the team by the default roles: linked, without password, with an incomplete
// profile. The account is active only if Keycloak's is enabled.
func (s *Service) createImportedUser(ctx context.Context, keycloakUser keycloak.AdminUser, email string, report *TransferReport) {
	identity := keycloak.Identity{
		Subject: keycloakUser.ID, Email: email, PreferredUsername: keycloakUser.Username,
		GivenName: keycloakUser.FirstName, FamilyName: keycloakUser.LastName,
	}
	input := auth.UserInput{
		Profile: auth.Profile{
			Email:     email,
			FirstName: cleanLine(keycloakUser.FirstName),
			LastName:  cleanLine(keycloakUser.LastName),
		},
		IsActive:        keycloakUser.IsEnabled,
		KeycloakSubject: keycloakUser.ID,
		// importUser only gets here with a verified address
		IsEmailConfirmed: true,
	}
	_, err := s.createAccountForKeycloakUser(ctx, input, auth.PasswordHash{}, deriveNickname(identity, email))
	switch {
	case errors.Is(err, auth.ErrKeycloakSubjectTaken):
		report.skip(email, reasonSubjectTaken)
	case errors.Is(err, auth.ErrEmailTaken):
		// Another account got this address since importUser looked it up (a parallel
		// import or login)
		report.skip(email, reasonEmailTaken)
	case err != nil:
		s.log.Warn("keycloak import: creating the account failed", "subject", keycloakUser.ID, "error", err)
		report.fail(email)
	default:
		report.Created++
	}
}

// ---------- Local password copies ----------

// ClearLocalPasswordCopies deletes the local password hash of linked accounts whose
// Keycloak account has a password (never of the first administrator). Accounts whose
// Keycloak account has no password yet keep it – deleting would lock the user out. So do those that have another Keycloak
// link by the time their copy is due, and those Keycloak has an error for, also because somebody has deleted the user there:
// the copy is the last password they have. If Keycloak as a whole does not answer, ErrUnavailable is returned and the loop
// stops; a database error stops it as well. The log names actor and the counts, also of a run that stopped halfway.
func (s *Service) ClearLocalPasswordCopies(ctx context.Context, actor *auth.CurrentUser) (CopiesReport, error) {
	var report CopiesReport

	// 1. Preconditions
	if !s.keycloak.IsEnabled() {
		return report, ErrUnavailable
	}
	client, err := s.keycloakClient(ctx)
	if err != nil {
		return report, err
	}
	linkedUsers, err := s.users.ListLinkedUsersWithLocalPassword(ctx)
	if err != nil {
		return report, err
	}

	// 2. Delete; what happened until an abort is logged as well
	err = s.clearPasswordCopiesOf(ctx, &bulkRun{client: client}, linkedUsers, &report)
	s.log.Info("local password copies cleared", append(actor.LogAttributes(), "cleared", report.Cleared, "kept", report.Kept,
		"failed", report.Failed, "is_complete", err == nil)...)
	return report, err
}

// clearPasswordCopiesOf deletes the local copy of every given account that has a password in Keycloak and counts the
// accounts; on an error the counts are those until then.
func (s *Service) clearPasswordCopiesOf(ctx context.Context, run *bulkRun, linkedUsers []auth.User, report *CopiesReport) error {
	for _, user := range linkedUsers {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		methods, err := run.client.LoginMethods(ctx, user.KeycloakSubject)
		if err != nil {
			if err := s.skipFailedAccount(ctx, run, &report.FailureList, user, err, "keycloak: checking for a password failed"); err != nil {
				return err
			}
			continue
		}
		if !methods.HasPassword {
			report.Kept++
			continue
		}
		switch _, err := s.users.ClearLocalPassword(ctx, user, auth.WaivedPasswordProof()); {
		case errors.Is(err, auth.ErrLinkChanged):
			// Keycloak was asked about another account than the one it belongs to now, if any
			report.Kept++
		case err != nil:
			return fmt.Errorf("clearing local password of user %d: %w", user.ID, err)
		default:
			report.Cleared++
		}
	}
	return nil
}
