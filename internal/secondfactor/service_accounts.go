// How many have a code: counts the accounts that get into the admin or the management area, for the page that turns the requirement on.

package secondfactor

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"time"

	"respawn/internal/auth"
	"respawn/internal/keycloak"
)

const (
	// maxCountedAccounts limits the questions to Keycloak.
	maxCountedAccounts = 200
	// maxParallelQuestions is how many accounts Keycloak is asked about at a time.
	maxParallelQuestions = 4
	// keycloakTimeout ends the questions of one page, however many are left.
	keycloakTimeout = 20 * time.Second
)

// keycloakCode says whether an account has a one-time code in Keycloak.
type keycloakCode string

const (
	keycloakCodeNone    keycloakCode = "" // also for an account that is not linked
	keycloakCodeSetUp   keycloakCode = "set_up"
	keycloakCodeUnknown keycloakCode = "unknown" // Keycloak gave no answer
)

// accountState is what one account has. It stays in this package: the page shows numbers, not who it is.
type accountState struct {
	auth.AreaAccount
	KeycloakCode keycloakCode
}

// isUnproven reports whether there is a code in Keycloak that has not counted here yet: either Keycloak does not name it (the mapper is missing), or
// the person has not logged in since.
func (state accountState) isUnproven() bool {
	return state.KeycloakCode == keycloakCodeSetUp && !state.HasKeycloakProof
}

// hasNoCode reports whether the account has no code at all and would stay outside for sure.
func (state accountState) hasNoCode() bool {
	return !state.HasOwnCode && state.KeycloakCode == keycloakCodeNone
}

// areaSummary counts the active accounts of one area. Every account is in one of the three counts at most, the rest gets in for sure.
type areaSummary struct {
	Area             auth.Area
	IsRequired       bool // the area asks for a second factor already
	AccountCount     int
	WithoutCodeCount int
	// UnprovenCount and UnknownCount: it cannot be told from here if the person gets in, because the code in Keycloak has not counted here yet or Keycloak
	// gave no answer. That includes an own code next to it: if the mapper is missing, no single code fits both sides.
	UnprovenCount int
	UnknownCount  int
}

// UncertainCount returns for how many accounts it cannot be told from here if they get in.
func (summary areaSummary) UncertainCount() int { return summary.UnprovenCount + summary.UnknownCount }

// summarizeArea counts the active accounts that may enter area. Locked ones get in nowhere, so they do not count.
func summarizeArea(states []accountState, area auth.Area, isRequired bool) areaSummary {
	summary := areaSummary{Area: area, IsRequired: isRequired}
	for _, state := range states {
		mayEnter := state.CanEnterAdmin
		if area == auth.AreaManagement {
			mayEnter = state.CanEnterManagement
		}
		if !state.IsActive || !mayEnter {
			continue
		}
		summary.AccountCount++
		switch {
		case state.hasNoCode():
			summary.WithoutCodeCount++
		case state.isUnproven():
			summary.UnprovenCount++
		case state.KeycloakCode == keycloakCodeUnknown:
			summary.UnknownCount++
		}
	}
	return summary
}

// accountReport feeds the numbers on the page (fragment second_factor_accounts). It names no account.
type accountReport struct {
	Summaries []areaSummary // admin, then management
	// CountedCount is how many accounts were looked at, locked ones included; TotalCount can be higher (maxCountedAccounts).
	CountedCount int
	TotalCount   int
}

// IsTruncated reports whether some accounts are missing in the numbers.
func (report accountReport) IsTruncated() bool { return report.TotalCount > report.CountedCount }

// HasUnproven reports whether the page has to explain what to do about codes in Keycloak that have not counted yet.
func (report accountReport) HasUnproven() bool {
	return slices.ContainsFunc(report.Summaries, func(summary areaSummary) bool { return summary.UnprovenCount > 0 })
}

// HasUnknown reports whether the page has to explain that Keycloak gave no answer.
func (report accountReport) HasUnknown() bool {
	return slices.ContainsFunc(report.Summaries, func(summary areaSummary) bool { return summary.UnknownCount > 0 })
}

// accountReporter answers how many have a code.
type accountReporter struct {
	requirement *Requirement
	accounts    *auth.Store
	keycloak    *keycloak.Service // nil-safe
	log         *slog.Logger
}

// newAccountReporter creates the reporter.
func newAccountReporter(requirement *Requirement, keycloakService *keycloak.Service) *accountReporter {
	return &accountReporter{requirement: requirement, accounts: requirement.codes.accounts, keycloak: keycloakService, log: requirement.log}
}

// load counts the accounts with access to one of the areas. That Keycloak does not answer is no error: its codes are unknown then. Not during an
// impersonation (errReportDuringImpersonation): whoever acts in the name of somebody else is not to learn how well the areas are protected.
func (reporter *accountReporter) load(ctx context.Context, actor *auth.CurrentUser) (accountReport, error) {
	if actor.IsImpersonating() {
		return accountReport{}, errReportDuringImpersonation
	}
	accounts, totalCount, err := reporter.accounts.ListAreaAccounts(ctx, maxCountedAccounts)
	if err != nil {
		return accountReport{}, err
	}
	codes := reporter.askKeycloak(ctx, accounts)
	states := make([]accountState, 0, len(accounts))
	for _, account := range accounts {
		states = append(states, accountState{AreaAccount: account, KeycloakCode: codes[account.ID]})
	}
	report := accountReport{CountedCount: len(accounts), TotalCount: totalCount}
	for _, area := range []auth.Area{auth.AreaAdmin, auth.AreaManagement} {
		report.Summaries = append(report.Summaries, summarizeArea(states, area, reporter.requirement.IsRequired(area)))
	}
	return report, nil
}

// askKeycloak returns the codes in Keycloak by account ID; an account that is missing has none. A connection that is switched on but cannot be used
// leaves them unknown. Switched off, codes there protect no login here.
func (reporter *accountReporter) askKeycloak(ctx context.Context, accounts []auth.AreaAccount) map[int64]keycloakCode {
	// 1. Who can have a code there? Unknown until Keycloak has answered
	codes := map[int64]keycloakCode{}
	var linkedAccounts []auth.AreaAccount
	if reporter.keycloak.IsSwitchedOn() {
		for _, account := range accounts {
			if account.KeycloakSubject != "" && !account.IsFirstAdmin {
				codes[account.ID] = keycloakCodeUnknown
				linkedAccounts = append(linkedAccounts, account)
			}
		}
	}
	if len(linkedAccounts) == 0 {
		return codes
	}

	// 2. Ask
	ctx, cancel := context.WithTimeout(ctx, keycloakTimeout) // ends with the visitor as well
	defer cancel()
	client, err := reporter.keycloak.Client(ctx)
	if err != nil {
		if ctx.Err() == nil {
			reporter.log.Warn("keycloak could not be asked who has a one-time code", "error", err)
		}
		return codes
	}
	for accountID, code := range askLoginMethods(ctx, client, linkedAccounts, reporter.log) {
		codes[accountID] = code
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		reporter.log.Warn("keycloak took too long to say who has a one-time code", "asked", len(linkedAccounts), "limit", keycloakTimeout)
	}
	return codes
}

// loginMethodsClient is what askLoginMethods needs of *keycloak.Client.
type loginMethodsClient interface {
	keycloak.UserCounter
	LoginMethods(ctx context.Context, subject string) (keycloak.LoginMethods, error)
}

// askLoginMethods asks client about every account, a few at a time, and returns the answers it got. It stops when ctx ends or Keycloak as a whole has
// failed. An account that is gone in Keycloak is missing in the answers like any other failure.
func askLoginMethods(ctx context.Context, client loginMethodsClient, accounts []auth.AreaAccount, log *slog.Logger) map[int64]keycloakCode {
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	var (
		mutex       sync.Mutex // guards answers and outageCheck
		answers     = map[int64]keycloakCode{}
		outageCheck keycloak.OutageCheck
		workers     sync.WaitGroup
		waiting     = make(chan auth.AreaAccount, len(accounts))
	)
	for _, account := range accounts {
		waiting <- account
	}
	close(waiting)
	ask := func(account auth.AreaAccount) {
		methods, err := client.LoginMethods(ctx, account.KeycloakSubject)
		mutex.Lock()
		defer mutex.Unlock()
		switch {
		case err == nil && methods.HasCode:
			answers[account.ID] = keycloakCodeSetUp
		case err == nil:
			answers[account.ID] = keycloakCodeNone
		case ctx.Err() != nil: // says nothing about Keycloak
		case errors.Is(err, keycloak.ErrNotFound):
			log.Warn("linked account does not exist in keycloak any more", "user_id", account.ID)
		case outageCheck.IsOutage(ctx, client, err):
			if ctx.Err() != nil {
				return // ended while Keycloak was asked once more: no outage either
			}
			log.Warn("keycloak does not answer who has a one-time code, stopped asking", "error", err)
			stop()
		default:
			log.Warn("keycloak did not answer whether an account has a one-time code", "user_id", account.ID, "error", err)
		}
	}
	for range min(maxParallelQuestions, len(accounts)) {
		workers.Go(func() {
			for account := range waiting {
				if ctx.Err() != nil {
					return
				}
				ask(account)
			}
		})
	}
	workers.Wait()
	return answers
}
