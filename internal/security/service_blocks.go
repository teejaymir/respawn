// The active blocks: listing them, matching them with their incidents and lifting them.

package security

import (
	"cmp"
	"context"
	"slices"
	"time"

	"respawn/internal/auth"
	"respawn/internal/ratelimit"
)

// ---------- Active blocks ----------

// activeBlocks returns the active blocks of this instance: the latest first, at the end those
// whose limit is used up but who have not been refused yet.
func (s *Service) activeBlocks() []ratelimit.Block {
	blocks := s.registry.Blocks()
	slices.SortFunc(blocks, func(left, right ratelimit.Block) int {
		return cmp.Or(right.ReportedAt.Compare(left.ReportedAt), right.BlockedUntil.Compare(left.BlockedUntil),
			cmp.Compare(left.ID, right.ID))
	})
	return blocks
}

// blockRow is one line of the active blocks.
type blockRow struct {
	ID            string // opaque, see ratelimit.Block
	Limiter       string // ratelimit.LimiterName, the template has the words
	ClientNetwork string
	Email         string // as typed
	UserID        int64  // account behind the address or of the limiter, 0 = none
	Nickname      string
	Count         int
	BlockedUntil  time.Time
	// HasBeenRefused is false while the limit is used up but nobody was turned away yet.
	HasBeenRefused bool
}

// describeBlocks turns blocks into lines of the page and looks up the accounts behind them.
func (s *Service) describeBlocks(ctx context.Context, blocks []ratelimit.Block) ([]blockRow, error) {
	// 1. Lines with cleaned texts: the address is whatever somebody typed
	rows := make([]blockRow, len(blocks))
	emails, userIDs := []string{}, []int64{}
	for i, block := range blocks {
		rows[i] = blockRow{ID: block.ID, Limiter: string(block.Limiter), ClientNetwork: block.Subject.ClientNetwork,
			Email: cleanText(block.Subject.Email, maxSubjectLength), UserID: block.Subject.UserID, Count: block.Count,
			BlockedUntil: block.BlockedUntil, HasBeenRefused: !block.ReportedAt.IsZero()}
		if rows[i].Email != "" {
			emails = append(emails, rows[i].Email)
		}
		if rows[i].UserID != 0 {
			userIDs = append(userIDs, rows[i].UserID)
		}
	}
	if len(emails)+len(userIDs) == 0 {
		return rows, nil
	}

	// 2. Accounts
	accounts, err := s.store.findAccounts(ctx, emails, userIDs)
	if err != nil {
		return nil, err
	}
	for i := range rows {
		index := slices.IndexFunc(accounts, func(candidate account) bool {
			return candidate.ID == rows[i].UserID || (rows[i].Email != "" && candidate.Email == rows[i].Email)
		})
		if index >= 0 {
			rows[i].UserID, rows[i].Nickname = accounts[index].ID, accounts[index].Nickname
		}
	}
	return rows, nil
}

// ---------- Incidents of active blocks ----------

// blockReport identifies the incident of a block: limiter, network and the moment it was
// reported. The moment is part of it, so an older incident of somebody who is blocked again does
// not look active.
type blockReport struct {
	limiter          string
	clientNetwork    string
	reportedAtMicros int64 // the precision of PostgreSQL
}

// reportOf builds the identification from the columns of an incident or the fields of a block.
func reportOf(limiter, clientNetwork string, reportedAt time.Time) blockReport {
	return blockReport{limiter: limiter, clientNetwork: clientNetwork, reportedAtMicros: reportedAt.UnixMicro()}
}

// reportsOf returns the identifications of the incidents of all blocks.
func reportsOf(blocks []ratelimit.Block) map[blockReport]bool {
	reports := map[blockReport]bool{}
	for _, block := range blocks {
		if !block.ReportedAt.IsZero() {
			reports[reportOf(string(block.Limiter), block.Subject.ClientNetwork, block.ReportedAt)] = true
		}
	}
	return reports
}

// ---------- Lifting a block ----------

// unblock lifts the block with the ID for actor. The incident is stored first: without a trace nothing
// is lifted. errLockedDuringImpersonation during an impersonation, because the trace must name the
// person who acted; errBlockNotFound when the block is over or the ID made up.
func (s *Service) unblock(ctx context.Context, actor *auth.CurrentUser, blockID string) error {
	if actor.IsImpersonating() {
		return errLockedDuringImpersonation
	}
	block, isFound := s.registry.Find(blockID)
	if !isFound {
		return errBlockNotFound
	}
	if err := s.store.insertIncident(ctx, newIncident{OccurredAt: time.Now(), Kind: KindUnblocked, ClientNetwork: block.Subject.ClientNetwork,
		UserID: block.Subject.UserID, UnblockedByUserID: actor.ID, Subject: block.Subject.Email, Detail: string(block.Limiter)}); err != nil {
		return err
	}
	// The block may have run out in the meantime, then there is nothing left to clear
	s.registry.Unblock(blockID)
	s.log.Info("block lifted", append(actor.LogAttributes(), "limiter", block.Limiter, "client", block.Subject.ClientNetwork,
		"user_id", block.Subject.UserID)...)
	return nil
}
