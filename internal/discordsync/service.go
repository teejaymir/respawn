// The service: loading what every synchronisation needs, bringing one member in line and the full run started by
// hand (Admin → Discord → "Jetzt abgleichen"). The ways in are in single_updates.go (after a change in Respawn),
// gateway_events.go (after one in Discord) and full_run.go.

package discordsync

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"respawn/internal/auth"
	"respawn/internal/discord"
	"respawn/internal/messages"
	"respawn/internal/syncgate"
	"respawn/web"
)

// Service synchronises roles and nicknames. All methods are nil-safe (a nil *Service does
// nothing) and safe for concurrent use. A full run and single updates never interleave: they
// share gate. The single updates called from requests (SyncUser, RemoveMember,
// RemoveDiscordRoles) are queued while a full run holds the gate and applied by that run when
// it is done instead of waiting for it; gateway events and the full run wait (Run).
type Service struct {
	users   *auth.Store
	discord *discord.Service
	log     *slog.Logger

	gate *syncgate.Gate[singleUpdate]
}

// NewService creates the service; discordService may be nil (then nothing is synchronised).
func NewService(users *auth.Store, discordService *discord.Service, log *slog.Logger) *Service {
	service := &Service{users: users, discord: discordService, log: log}
	service.gate = syncgate.New(service.applySingleUpdate, singleUpdateTimeout)
	return service
}

// IsConnectionUsable reports whether the Discord connection is switched on and complete, so
// there is something to synchronise. Nil-safe; the ticker uses it to stay silent.
func (s *Service) IsConnectionUsable() bool {
	return s != nil && s.discord.IsEnabled()
}

// ---------- What every operation needs ----------

// syncContext is what every operation needs from Discord and the database once: the client,
// the settings, the mapping and – loaded on first need – the server (owner and role names).
type syncContext struct {
	client   *discord.Client
	settings discord.Settings
	// guild is nil until loadGuild fetched it. Most operations never need it: gateway events
	// caused by Respawn's own changes plan nothing, so loading the server for each of them
	// would cost one GET /guilds/{id} per event for nothing.
	guild *discord.Guild
	// managedRoleIDs are all mapped Discord roles; discordRoleIDByRole maps a Respawn role ID
	// to its Discord role.
	managedRoleIDs      map[string]bool
	discordRoleIDByRole map[int64]string
}

// prepare loads the syncContext without the server (see loadGuild). Failures of Discord are
// ErrUnavailable; database errors pass through.
func (s *Service) prepare(ctx context.Context) (*syncContext, error) {
	// 1. Discord client
	settings := s.discord.Current()
	client, err := s.discord.Client()
	if err != nil {
		return nil, wrapUnavailable(err)
	}

	// 2. Mapping
	mappings, err := s.discord.ListRoleMappings(ctx)
	if err != nil {
		return nil, err
	}
	run := &syncContext{client: client, settings: settings,
		managedRoleIDs: map[string]bool{}, discordRoleIDByRole: map[int64]string{}}
	for _, mapping := range mappings {
		run.managedRoleIDs[mapping.DiscordRoleID] = true
		run.discordRoleIDByRole[mapping.RoleID] = mapping.DiscordRoleID
	}
	return run, nil
}

// accountStateFor describes a linked Respawn account for the planner.
func (run *syncContext) accountStateFor(user auth.User) accountState {
	account := accountState{IsLinked: true, IsActive: user.IsActive, Nickname: user.Nickname}
	for _, role := range user.Roles {
		if discordRoleID := run.discordRoleIDByRole[role.ID]; discordRoleID != "" {
			account.DesiredRoleIDs = append(account.DesiredRoleIDs, discordRoleID)
		}
	}
	return account
}

// loadGuild returns the server (owner and roles), fetching it from Discord at most once per
// syncContext – a full run asks for it once, a single update only when it needs it.
func (run *syncContext) loadGuild(ctx context.Context) (discord.Guild, error) {
	if run.guild == nil {
		guild, err := run.client.Guild(ctx, run.settings.GuildID)
		if err != nil {
			return discord.Guild{}, wrapUnavailable(err)
		}
		run.guild = &guild
	}
	return *run.guild, nil
}

// roleName returns the name of a Discord role for problem texts (the ID if Discord does not
// list it any more or the server cannot be loaded – the problem is reported either way).
func (run *syncContext) roleName(ctx context.Context, roleID string) string {
	guild, err := run.loadGuild(ctx)
	if err != nil {
		return roleID
	}
	for _, role := range guild.Roles {
		if role.ID == roleID {
			return role.Name
		}
	}
	return roleID
}

// wrapUnavailable marks an error of a Discord call as ErrUnavailable, keeping the cause.
func wrapUnavailable(err error) error {
	if errors.Is(err, ErrUnavailable) {
		return err
	}
	return fmt.Errorf("%w: %w", ErrUnavailable, err)
}

// isMemberProblem reports whether Discord refused a change for this one member – missing
// permission or hierarchy (403), unknown member or role (404), a value it does not accept
// (400). Those are problems of the report; for anything else hasDiscordFailed decides.
func isMemberProblem(err error) bool {
	if errors.Is(err, discord.ErrForbidden) || errors.Is(err, discord.ErrNotFound) {
		return true
	}
	var apiError *discord.APIError
	return errors.As(err, &apiError) && apiError.Status == 400
}

// guildReader is the request that tells whether Discord answers at all; *discord.Client has it.
type guildReader interface {
	Guild(ctx context.Context, guildID string) (discord.Guild, error)
}

// hasDiscordFailed reports whether a change that failed with err means that Discord cannot be used at the moment, so the
// operation has to stop: no answer, rate limited, the bot token is refused, the operation itself has ended, or Discord
// does not answer a simple request either. Otherwise it is an error about this one change (a 500, say), and
// the next member can go on: one that always fails must not hold up all others, run after run.
func hasDiscordFailed(ctx context.Context, client guildReader, guildID string, err error) bool {
	if ctx.Err() != nil || errors.Is(err, discord.ErrRateLimited) || errors.Is(err, discord.ErrInvalidToken) {
		return true
	}
	var apiError *discord.APIError
	if !errors.As(err, &apiError) {
		return true
	}
	_, probeError := client.Guild(ctx, guildID)
	return probeError != nil
}

// ---------- One member ----------

// problemSubject fills the problem texts: which role, which member.
type problemSubject struct {
	RoleName   string
	MemberName string
}

// roleNotAddedText, roleNotRemovedText and nickNotChangedText are the problem texts of the
// three changes applyChanges sends.
func roleNotAddedText(subject problemSubject) string {
	return messages.TextWith("discordsync.problem_role_not_added", subject)
}

// roleNotRemovedText: see roleNotAddedText.
func roleNotRemovedText(subject problemSubject) string {
	return messages.TextWith("discordsync.problem_role_not_removed", subject)
}

// nickNotChangedText: see roleNotAddedText.
func nickNotChangedText(subject problemSubject) string {
	return messages.TextWith("discordsync.problem_nick_not_changed", subject)
}

// memberFailedText is the problem text when Discord answered a change with an error of its own.
func memberFailedText(subject problemSubject) string {
	return messages.TextWith("discordsync.problem_member_failed", subject)
}

// applyChanges sends the planned changes of one member to Discord (rule 4) and counts them in
// report. A change Discord refuses for this member is a problem in the report (and, with
// shouldLogProblems, a warning – single updates have no report to show); the other changes
// are still tried. The same goes for a change Discord answered with an error of its own, once
// per member and always with a warning. If Discord cannot be used at all, that is returned.
func (s *Service) applyChanges(ctx context.Context, run *syncContext, member discord.Member, changes memberChanges,
	report *Report, shouldLogProblems bool) error {
	guildID := run.settings.GuildID
	subject := problemSubject{MemberName: member.Username}

	// handleFailure sorts a failed call into "problem" (nil) or "stop" (the error);
	// problemText picks the message of the report
	hasReportedFailure := false
	handleFailure := func(err error, logMessage, roleID string, problemText func(problemSubject) string) error {
		isRefused := isMemberProblem(err)
		if !isRefused && hasDiscordFailed(ctx, run.client, guildID, err) {
			return wrapUnavailable(err)
		}
		if shouldLogProblems || !isRefused {
			s.log.Warn(logMessage, append([]any{"discord_user_id", member.UserID, "discord_role_id", roleID},
				discord.ErrorLogAttributes(err)...)...)
		}
		if !isRefused {
			if !hasReportedFailure {
				report.addProblem(memberFailedText(subject))
			}
			hasReportedFailure = true
			return nil
		}
		subject.RoleName = run.roleName(ctx, roleID)
		report.addProblem(problemText(subject))
		return nil
	}

	// 1. Roles, one request each
	for _, roleID := range changes.RoleIDsToAdd {
		if err := run.client.AddMemberRole(ctx, guildID, member.UserID, roleID); err != nil {
			if stopErr := handleFailure(err, "discord sync: adding a role failed", roleID, roleNotAddedText); stopErr != nil {
				return stopErr
			}
			continue
		}
		report.RolesAdded++
	}
	for _, roleID := range changes.RoleIDsToRemove {
		if err := run.client.RemoveMemberRole(ctx, guildID, member.UserID, roleID); err != nil {
			if stopErr := handleFailure(err, "discord sync: removing a role failed", roleID, roleNotRemovedText); stopErr != nil {
				return stopErr
			}
			continue
		}
		report.RolesRemoved++
	}

	// 2. Nickname
	if changes.ShouldChangeNick {
		if err := run.client.SetMemberNick(ctx, guildID, member.UserID, changes.Nick); err != nil {
			return handleFailure(err, "discord sync: changing the nickname failed", "", nickNotChangedText)
		}
		report.NicknamesChanged++
	}
	return nil
}

// syncMember brings one member as Discord reported it in line with Respawn: account is the
// linked Respawn account (zero value = not linked). No extra request to read the member –
// the gateway part can call it with the member from GUILD_MEMBER_ADD/UPDATE; its own
// changes come back as events that then find nothing to do.
func (s *Service) syncMember(ctx context.Context, run *syncContext, member discord.Member, account accountState,
	report *Report, shouldLogProblems bool) error {
	// 1. Plan as if the member did not own the server: no Discord request needed
	state := memberState{RoleIDs: member.RoleIDs, Nick: member.Nick, IsBot: member.IsBot}
	changes := planMemberChanges(state, account, run.managedRoleIDs, run.settings.IsNicknameSyncEnabled)
	if changes.isEmpty() {
		return nil
	}

	// 2. The owner only matters for the nickname (rule 3): owning the server can only drop the
	// nickname change, so the server is loaded just when one is planned
	if changes.ShouldChangeNick {
		guild, err := run.loadGuild(ctx)
		if err != nil {
			return err
		}
		state.IsGuildOwner = member.UserID == guild.OwnerID
		changes = planMemberChanges(state, account, run.managedRoleIDs, run.settings.IsNicknameSyncEnabled)
		if changes.isEmpty() {
			return nil
		}
	}
	return s.applyChanges(ctx, run, member, changes, report, shouldLogProblems)
}

// recordGuildMembership stores is_guild_member when it changed. The link may be gone or replaced
// meanwhile (in another request) – that is no failure.
func (s *Service) recordGuildMembership(ctx context.Context, link discord.Link, isGuildMember bool) {
	if link.IsGuildMember == isGuildMember {
		return
	}
	err := s.discord.SetGuildMember(ctx, link.UserID, link.DiscordUserID, isGuildMember)
	if err != nil && !errors.Is(err, discord.ErrNotLinked) {
		s.log.Warn("discord sync: storing the server membership failed", "user_id", link.UserID, "error", err)
	}
}

// ---------- Started by hand ----------

// Answers of SynchronizeNow for the admin page.
var (
	errSyncDisabled    = &web.UserError{Status: http.StatusConflict, Message: messages.Text("discordsync.sync_disabled")}
	errSyncUnavailable = &web.UserError{Status: http.StatusServiceUnavailable, Message: messages.Text("discordsync.sync_unavailable")}
)

// SynchronizeNow runs a full synchronisation in the name of actor. The connection must be switched on
// (409 otherwise): switched off, Respawn leaves Discord alone. Discord not usable is 503; the log keeps
// the cause.
func (s *Service) SynchronizeNow(ctx context.Context, actor *auth.CurrentUser) (Report, error) {
	if !s.IsConnectionUsable() {
		return Report{}, errSyncDisabled
	}
	s.log.Info("discord sync started by hand", actor.LogAttributes()...)
	report, err := s.Synchronize(ctx)
	if errors.Is(err, ErrUnavailable) {
		s.log.Warn("manual discord sync failed", discord.ErrorLogAttributes(err)...)
		return report, errSyncUnavailable
	}
	return report, err
}

// LastSyncRun returns the last full run since the start; false if there was none.
func (s *Service) LastSyncRun() (discord.SyncRun, bool) {
	return s.discord.LastSyncRun()
}
