// The full run: compares every member of the server with Respawn and records the result for the admin page.

package discordsync

import (
	"context"
	"errors"
	"time"

	"respawn/internal/auth"
	"respawn/internal/discord"
	"respawn/internal/messages"
)

// newSyncRun converts a finished run into the record shown on the admin page. A failed run
// carries the generic failure marker as its last problem text.
func newSyncRun(report Report, runErr error) discord.SyncRun {
	run := discord.SyncRun{
		FinishedAt:     time.Now(),
		MembersChecked: report.MembersChecked, RolesAdded: report.RolesAdded, RolesRemoved: report.RolesRemoved,
		NicknamesChanged: report.NicknamesChanged,
		Problems:         report.Problems,
	}
	if runErr != nil {
		run.IsFailed = true
		run.Problems = append(append([]string(nil), run.Problems...), messages.Text("discordsync.run_failed"))
	}
	return run
}

// Synchronize is the full run (rule 6): every member of the server is compared with
// Respawn and corrected, is_guild_member is set for every link, and the run is recorded for
// the admin page. ErrUnavailable if the connection is off or Discord failed; what was
// changed until then stays, the next run continues.
func (s *Service) Synchronize(ctx context.Context) (Report, error) {
	if s == nil {
		return Report{}, nil
	}
	// The gate also applies the single updates that came in meanwhile, after the run and
	// before the next one can start – also when the run failed
	var report Report
	var err error
	s.gate.Run(ctx, func() {
		report, err = s.synchronize(ctx)
		s.discord.RecordSyncRun(newSyncRun(report, err))
	})
	if err != nil {
		return report, err
	}
	// A run without changes happens every few minutes and would only fill the log
	if report.hasChanges() || report.ProblemCount > 0 {
		s.log.Info("discord sync finished", "members_checked", report.MembersChecked,
			"roles_added", report.RolesAdded, "roles_removed", report.RolesRemoved,
			"nicknames_changed", report.NicknamesChanged, "problems", report.ProblemCount)
	}
	return report, nil
}

// synchronize is the body of Synchronize; the gate is held.
func (s *Service) synchronize(ctx context.Context) (Report, error) {
	var report Report

	// 1. Mapping and all members (the server follows when a change needs it)
	if !s.discord.IsEnabled() {
		return report, ErrUnavailable
	}
	run, err := s.prepare(ctx)
	if err != nil {
		return report, err
	}
	members, err := run.client.ListGuildMembers(ctx, run.settings.GuildID)
	if err != nil {
		return report, wrapUnavailable(err)
	}

	// 2. All links with their accounts (one query per linked account is fine at LAN scale)
	links, err := s.discord.ListLinks(ctx)
	if err != nil {
		return report, err
	}
	linkByDiscordUserID := make(map[string]discord.Link, len(links))
	for _, link := range links {
		linkByDiscordUserID[link.DiscordUserID] = link
	}

	// 3. Every member: compare and correct
	isOnServer := map[string]bool{}
	for _, member := range members {
		if ctx.Err() != nil {
			return report, ctx.Err()
		}
		isOnServer[member.UserID] = true
		report.MembersChecked++
		var account accountState
		if link, isLinked := linkByDiscordUserID[member.UserID]; isLinked {
			user, err := s.users.GetUser(ctx, link.UserID)
			if errors.Is(err, auth.ErrNotFound) {
				continue // deleted meanwhile; the cascade removed the link as well
			}
			if err != nil {
				return report, err
			}
			account = run.accountStateFor(user)
		}
		if err := s.syncMember(ctx, run, member, account, &report, false); err != nil {
			return report, err
		}
	}

	// 4. Server membership of every link
	for _, link := range links {
		s.recordGuildMembership(ctx, link, isOnServer[link.DiscordUserID])
	}
	return report, nil
}
