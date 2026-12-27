package discordsync

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"

	"respawn/internal/discord"
	"respawn/internal/discord/gateway"
)

// Role IDs of the planner tests: two mapped roles, one foreign role.
const (
	mappedParticipantRoleID = "720000000000000002"
	mappedOrgaRoleID        = "800000000000000001"
	foreignRoleID           = "720000000000000009"
)

// TestPlanMemberChanges checks the rules for roles and nicknames.
func TestPlanMemberChanges(t *testing.T) {
	managed := map[string]bool{mappedParticipantRoleID: true, mappedOrgaRoleID: true}
	activeParticipant := accountState{IsLinked: true, IsActive: true, DesiredRoleIDs: []string{mappedParticipantRoleID}, Nickname: "Anna"}
	longNickname := strings.Repeat("ä", 40)

	cases := []struct {
		name              string
		member            memberState
		account           accountState
		isNicknameSyncOn  bool
		wantAdd, wantDrop []string
		wantNickChange    bool
		wantNick          string
	}{
		{name: "bot is skipped", member: memberState{IsBot: true, RoleIDs: []string{mappedOrgaRoleID}, Nick: "x"},
			account: accountState{}, isNicknameSyncOn: true},
		{name: "linked active member gets roles and nickname", member: memberState{},
			account: activeParticipant, isNicknameSyncOn: true,
			wantAdd: []string{mappedParticipantRoleID}, wantNickChange: true, wantNick: "Anna"},
		{name: "nothing to do", member: memberState{RoleIDs: []string{mappedParticipantRoleID}, Nick: "Anna"},
			account: activeParticipant, isNicknameSyncOn: true},
		{name: "unlinked member loses mapped roles, nickname untouched",
			member:  memberState{RoleIDs: []string{foreignRoleID, mappedOrgaRoleID}, Nick: "Own name"},
			account: accountState{}, isNicknameSyncOn: true, wantDrop: []string{mappedOrgaRoleID}},
		{name: "unmanaged roles are never touched",
			member:           memberState{RoleIDs: []string{foreignRoleID, mappedParticipantRoleID}, Nick: "Anna"},
			account:          accountState{IsLinked: true, IsActive: true, DesiredRoleIDs: []string{foreignRoleID, mappedParticipantRoleID}, Nickname: "Anna"},
			isNicknameSyncOn: true},
		{name: "locked account loses mapped roles and nickname",
			member:           memberState{RoleIDs: []string{mappedParticipantRoleID, foreignRoleID}, Nick: "Anna"},
			account:          accountState{IsLinked: true, IsActive: false, DesiredRoleIDs: []string{mappedParticipantRoleID}, Nickname: "Anna"},
			isNicknameSyncOn: true, wantDrop: []string{mappedParticipantRoleID}, wantNickChange: true, wantNick: ""},
		{name: "locked account without nickname: no reset",
			member: memberState{}, account: accountState{IsLinked: true}, isNicknameSyncOn: true},
		{name: "nickname cut to 32 characters",
			member: memberState{RoleIDs: []string{mappedParticipantRoleID}}, account: accountState{IsLinked: true, IsActive: true,
				DesiredRoleIDs: []string{mappedParticipantRoleID}, Nickname: longNickname},
			isNicknameSyncOn: true, wantNickChange: true, wantNick: strings.Repeat("ä", 32)},
		{name: "nickname already cut: no change",
			member:           memberState{RoleIDs: []string{mappedParticipantRoleID}, Nick: strings.Repeat("ä", 32)},
			account:          accountState{IsLinked: true, IsActive: true, DesiredRoleIDs: []string{mappedParticipantRoleID}, Nickname: longNickname},
			isNicknameSyncOn: true},
		{name: "nickname sync off", member: memberState{Nick: "Old"}, account: activeParticipant,
			wantAdd: []string{mappedParticipantRoleID}},
		{name: "guild owner gets roles, nickname untouched", member: memberState{IsGuildOwner: true, Nick: "Boss"},
			account: activeParticipant, isNicknameSyncOn: true, wantAdd: []string{mappedParticipantRoleID}},
		{name: "union of several respawn roles, duplicates once",
			member: memberState{RoleIDs: []string{mappedParticipantRoleID, mappedParticipantRoleID}, Nick: "Anna"},
			account: accountState{IsLinked: true, IsActive: true, Nickname: "Anna",
				DesiredRoleIDs: []string{mappedOrgaRoleID, mappedParticipantRoleID, mappedOrgaRoleID}},
			isNicknameSyncOn: true, wantAdd: []string{mappedOrgaRoleID}},
		{name: "role no longer wanted is removed once",
			member:  memberState{RoleIDs: []string{mappedOrgaRoleID, mappedParticipantRoleID, mappedOrgaRoleID}, Nick: "Anna"},
			account: activeParticipant, isNicknameSyncOn: true, wantDrop: []string{mappedOrgaRoleID}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			changes := planMemberChanges(testCase.member, testCase.account, managed, testCase.isNicknameSyncOn)
			if !slices.Equal(changes.RoleIDsToAdd, testCase.wantAdd) || !slices.Equal(changes.RoleIDsToRemove, testCase.wantDrop) {
				t.Errorf("roles: add %v remove %v, want add %v remove %v",
					changes.RoleIDsToAdd, changes.RoleIDsToRemove, testCase.wantAdd, testCase.wantDrop)
			}
			if changes.ShouldChangeNick != testCase.wantNickChange || changes.Nick != testCase.wantNick {
				t.Errorf("nick: change %v %q, want %v %q", changes.ShouldChangeNick, changes.Nick, testCase.wantNickChange, testCase.wantNick)
			}
			wantEmpty := len(testCase.wantAdd) == 0 && len(testCase.wantDrop) == 0 && !testCase.wantNickChange
			if changes.isEmpty() != wantEmpty {
				t.Errorf("isEmpty = %v, want %v", changes.isEmpty(), wantEmpty)
			}
		})
	}
}

// applyMemberChanges plays Discord: the member as it looks after the changes were sent – what
// the following GUILD_MEMBER_UPDATE event carries.
func applyMemberChanges(member memberState, changes memberChanges) memberState {
	roleIDs := slices.DeleteFunc(slices.Clone(member.RoleIDs), func(roleID string) bool {
		return slices.Contains(changes.RoleIDsToRemove, roleID)
	})
	member.RoleIDs = append(roleIDs, changes.RoleIDsToAdd...)
	if changes.ShouldChangeNick {
		member.Nick = changes.Nick
	}
	return member
}

// TestOwnChangesPlanNothing checks that the event caused by Respawn's own change finds
// nothing to do (rule 9) – otherwise every correction would trigger the next one.
func TestOwnChangesPlanNothing(t *testing.T) {
	managed := map[string]bool{mappedParticipantRoleID: true, mappedOrgaRoleID: true}
	members := []memberState{
		{},
		{RoleIDs: []string{foreignRoleID, mappedOrgaRoleID}, Nick: "Someone"},
		{RoleIDs: []string{mappedParticipantRoleID}, Nick: "Anna"},
		{IsGuildOwner: true, RoleIDs: []string{mappedOrgaRoleID}, Nick: "Boss"},
	}
	accounts := []accountState{
		{},
		{IsLinked: true},
		{IsLinked: true, IsActive: true, DesiredRoleIDs: []string{mappedParticipantRoleID}, Nickname: "Anna"},
		{IsLinked: true, IsActive: true, DesiredRoleIDs: []string{mappedOrgaRoleID, foreignRoleID, mappedOrgaRoleID},
			Nickname: " " + strings.Repeat("x", 31) + " trailing part "},
	}
	for memberIndex, member := range members {
		for accountIndex, account := range accounts {
			for _, isNicknameSyncOn := range []bool{true, false} {
				changes := planMemberChanges(member, account, managed, isNicknameSyncOn)
				afterwards := applyMemberChanges(member, changes)
				if again := planMemberChanges(afterwards, account, managed, isNicknameSyncOn); !again.isEmpty() {
					t.Errorf("member %d, account %d, nickname sync %v: second plan %+v", memberIndex, accountIndex, isNicknameSyncOn, again)
				}
			}
		}
	}
}

// TestNickFor checks cutting and trimming of nicknames.
func TestNickFor(t *testing.T) {
	cases := map[string]string{
		"Anna":                         "Anna",
		"  Anna  ":                     "Anna",
		strings.Repeat("a", 31) + " b": strings.Repeat("a", 31),
		strings.Repeat("😀", 33):        strings.Repeat("😀", 32),
		"":                             "",
	}
	for nickname, want := range cases {
		if got := nickFor(nickname); got != want {
			t.Errorf("nickFor(%q) = %q, want %q", nickname, got, want)
		}
	}
}

// TestReportProblemsCapped checks that the problem list stops growing at the cap while the
// count goes on.
func TestReportProblemsCapped(t *testing.T) {
	var report Report
	for range maxReportedProblems + 5 {
		report.addProblem("problem")
	}
	if report.ProblemCount != maxReportedProblems+5 || len(report.Problems) != maxReportedProblems {
		t.Fatalf("count %d, texts %d", report.ProblemCount, len(report.Problems))
	}
}

// TestIsMemberProblem checks which Discord failures count as problems of one member.
func TestIsMemberProblem(t *testing.T) {
	cases := []struct {
		err  error
		want bool
	}{
		{discord.ErrForbidden, true},
		{discord.ErrNotFound, true},
		{&discord.APIError{Status: 400}, true},
		{discord.ErrUnavailable, false},
		{discord.ErrRateLimited, false},
		{errors.New("other"), false},
	}
	for _, testCase := range cases {
		if got := isMemberProblem(testCase.err); got != testCase.want {
			t.Errorf("isMemberProblem(%v) = %v, want %v", testCase.err, got, testCase.want)
		}
	}
}

// probeOfDiscord is a guildReader with a fixed answer; it counts how often it was asked.
type probeOfDiscord struct {
	err          error
	requestCount int
}

// Guild is the check whether Discord answers at all.
func (probe *probeOfDiscord) Guild(context.Context, string) (discord.Guild, error) {
	probe.requestCount++
	return discord.Guild{}, probe.err
}

// TestHasDiscordFailed checks which failures end an operation and which ones concern only one change.
func TestHasDiscordFailed(t *testing.T) {
	ended, end := context.WithCancel(context.Background())
	end()
	serverError := &discord.APIError{Status: 503}
	for name, testCase := range map[string]struct {
		ctx        context.Context
		err        error
		probeError error
		want       bool
		wantProbes int
	}{
		"error of discord, the server can be read":  {context.Background(), serverError, nil, false, 1},
		"error of discord, nothing can be read":     {context.Background(), serverError, discord.ErrUnavailable, true, 1},
		"no answer at all":                          {context.Background(), discord.ErrUnavailable, nil, true, 0},
		"rate limited: no further request":          {context.Background(), discord.ErrRateLimited, nil, true, 0},
		"bot token refused":                         {context.Background(), discord.ErrInvalidToken, nil, true, 0},
		"the operation has ended (server shutdown)": {ended, serverError, nil, true, 0},
	} {
		probe := &probeOfDiscord{err: testCase.probeError}
		if got := hasDiscordFailed(testCase.ctx, probe, "1", testCase.err); got != testCase.want || probe.requestCount != testCase.wantProbes {
			t.Errorf("%s: got %v with %d probes, want %v with %d", name, got, probe.requestCount, testCase.want, testCase.wantProbes)
		}
	}
}

// TestSwitchedOffDoesNothing checks that a nil service and a service without Discord
// connection never act and never fail: every hook is safe to call unconditionally.
func TestSwitchedOffDoesNothing(t *testing.T) {
	ctx := context.Background()
	for name, service := range map[string]*Service{
		"nil service":        nil,
		"no discord service": NewService(nil, nil, slog.New(slog.DiscardHandler)),
	} {
		if service.IsConnectionUsable() {
			t.Errorf("%s: connection usable", name)
		}
		service.SyncUser(ctx, 1)
		service.RemoveMember(ctx, "750000000000000001")
		service.RemoveDiscordRoles(ctx, []string{mappedOrgaRoleID})
		service.HandleRoleDeleted(ctx, mappedOrgaRoleID)
		service.CorrectMember(ctx, discord.Member{UserID: "750000000000000001"})
		service.MemberLeft(ctx, "750000000000000001")
	}
	// Gateway events without a connection: nothing happens, whatever the guild
	handler := NewGatewayHandler(NewService(nil, nil, slog.New(slog.DiscardHandler)))
	handler.OnReady(ctx)
	handler.OnMemberAdd(ctx, gateway.Member{UserID: "750000000000000001"})
	handler.OnMemberUpdate(ctx, gateway.Member{UserID: "750000000000000001"})
	handler.OnMemberRemove(ctx, "", "750000000000000001")
	if _, err := (*Service)(nil).Synchronize(ctx); err != nil {
		t.Errorf("nil service: Synchronize = %v", err)
	}
	if _, err := NewService(nil, nil, slog.New(slog.DiscardHandler)).Synchronize(ctx); !errors.Is(err, ErrUnavailable) {
		t.Errorf("without connection: Synchronize = %v, want ErrUnavailable", err)
	}
}
