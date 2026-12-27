// Database access for the linked accounts (table discord_links).

package discord

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"respawn/internal/auth"
	"respawn/internal/database"
)

// discordUserIDConstraint is the unique index on discord_links.discord_user_id (the name
// PostgreSQL gives an inline UNIQUE constraint).
const discordUserIDConstraint = "discord_links_discord_user_id_key"

// linkColumns are the columns of discord_links that make up a Link, in the order scanLink
// reads them.
const linkColumns = `user_id, discord_user_id, username, display_name, is_guild_member,
		       has_blocked_direct_messages, linked_at`

// scanLink reads one row selected with linkColumns.
func scanLink(row pgx.Row) (Link, error) {
	var link Link
	err := row.Scan(&link.UserID, &link.DiscordUserID, &link.Username, &link.DisplayName,
		&link.IsGuildMember, &link.HasBlockedDirectMessages, &link.LinkedAt)
	return link, err
}

// getLinkWhere returns the one link matching condition, a fixed SQL condition with the
// placeholder $1 for value (never built from input); ErrNotLinked when none matches.
func (s *Store) getLinkWhere(ctx context.Context, condition string, value any) (Link, error) {
	link, err := scanLink(s.db.QueryRow(ctx, `SELECT `+linkColumns+` FROM discord_links WHERE `+condition, value))
	if errors.Is(err, pgx.ErrNoRows) {
		return Link{}, ErrNotLinked
	}
	if err != nil {
		return Link{}, err
	}
	return link, nil
}

// GetLink returns the link of an account; ErrNotLinked when it has none.
func (s *Store) GetLink(ctx context.Context, userID int64) (Link, error) {
	return s.getLinkWhere(ctx, "user_id = $1", userID)
}

// GetLinkByDiscordUserID returns the link of a Discord account; ErrNotLinked when no Respawn
// account is linked with it.
func (s *Store) GetLinkByDiscordUserID(ctx context.Context, discordUserID string) (Link, error) {
	return s.getLinkWhere(ctx, "discord_user_id = $1", discordUserID)
}

// ListLinks returns all links, ordered by Respawn account ID (no paging: a LAN party has
// hundreds of members, not millions).
func (s *Store) ListLinks(ctx context.Context) ([]Link, error) {
	rows, err := s.db.Query(ctx, `SELECT `+linkColumns+` FROM discord_links ORDER BY user_id`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Link, error) { return scanLink(row) })
}

// SaveLink links an account with a Discord user (names shortened to the column limits) and
// returns the Discord user ID that was linked before ("" = none). In one transaction:
//   - the Discord user is linked with another account: ErrDiscordAccountTaken, nothing changes;
//   - the account does not exist (any more): auth.ErrNotFound;
//   - the account was linked with another Discord user: the row is replaced, and everything
//     that belonged to the previous Discord account (DM channel, server membership, blocked
//     DMs, link time) starts over; the notification switch is the member's choice and stays;
//   - the same Discord user again: only the names are refreshed.
func (s *Store) SaveLink(ctx context.Context, userID int64, discordUser User) (string, error) {
	username, displayName := linkNames(discordUser)
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// 1. The previous link, locked until the end of the transaction
	var previousDiscordUserID string
	err = tx.QueryRow(ctx, `SELECT discord_user_id FROM discord_links WHERE user_id = $1 FOR UPDATE`, userID).
		Scan(&previousDiscordUserID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", err
	}

	// 2. Insert or replace. The unique index on discord_user_id refuses a Discord account
	//    that belongs to someone else – checked by the database, so two simultaneous
	//    callbacks cannot both win.
	_, err = tx.Exec(ctx, `
		INSERT INTO discord_links (user_id, discord_user_id, username, display_name)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (user_id) DO UPDATE SET
		    discord_user_id = EXCLUDED.discord_user_id,
		    username = EXCLUDED.username,
		    display_name = EXCLUDED.display_name,
		    dm_channel_id = CASE WHEN discord_links.discord_user_id = EXCLUDED.discord_user_id
		                         THEN discord_links.dm_channel_id ELSE '' END,
		    is_guild_member = discord_links.discord_user_id = EXCLUDED.discord_user_id AND discord_links.is_guild_member,
		    has_blocked_direct_messages = discord_links.discord_user_id = EXCLUDED.discord_user_id
		                                  AND discord_links.has_blocked_direct_messages,
		    linked_at = CASE WHEN discord_links.discord_user_id = EXCLUDED.discord_user_id
		                     THEN discord_links.linked_at ELSE now() END,
		    updated_at = now()`, userID, discordUser.ID, username, displayName)
	if database.IsUniqueViolation(err, discordUserIDConstraint) {
		return "", ErrDiscordAccountTaken
	}
	if database.IsForeignKeyViolation(err) {
		return "", auth.ErrNotFound // the account was deleted meanwhile
	}
	if err != nil {
		return "", err
	}
	return previousDiscordUserID, tx.Commit(ctx)
}

// DeleteLink removes the link of an account and returns the Discord user ID it had;
// ErrNotLinked when there was none.
func (s *Store) DeleteLink(ctx context.Context, userID int64) (string, error) {
	var discordUserID string
	err := s.db.QueryRow(ctx, `DELETE FROM discord_links WHERE user_id = $1 RETURNING discord_user_id`, userID).
		Scan(&discordUserID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotLinked
	}
	return discordUserID, err
}

// The three notes below record what Discord said about one Discord account. Between asking Discord and
// writing the note the member may have linked another one, so discordUserID is part of the condition:
// what is true for the former account must not end up at the new one.

// SetGuildMember records whether the linked Discord account is on the server; ErrNotLinked when the
// account is not (or no longer) linked with it.
func (s *Store) SetGuildMember(ctx context.Context, userID int64, discordUserID string, isGuildMember bool) error {
	return expectOneRow(s.db.Exec(ctx, `
		UPDATE discord_links SET is_guild_member = $3, updated_at = now()
		WHERE user_id = $1 AND discord_user_id = $2`, userID, discordUserID, isGuildMember))
}

// SetDirectMessageChannel remembers the direct message channel of a linked Discord account, so the
// next message does not open it again; ErrNotLinked like SetGuildMember.
func (s *Store) SetDirectMessageChannel(ctx context.Context, userID int64, discordUserID, channelID string) error {
	return expectOneRow(s.db.Exec(ctx, `
		UPDATE discord_links SET dm_channel_id = $3, updated_at = now()
		WHERE user_id = $1 AND discord_user_id = $2`, userID, discordUserID, channelID))
}

// SetBlockedDirectMessages records whether Discord refused direct messages to the linked Discord
// account (error 50007); ErrNotLinked like SetGuildMember.
func (s *Store) SetBlockedDirectMessages(ctx context.Context, userID int64, discordUserID string, hasBlockedDirectMessages bool) error {
	return expectOneRow(s.db.Exec(ctx, `
		UPDATE discord_links SET has_blocked_direct_messages = $3, updated_at = now()
		WHERE user_id = $1 AND discord_user_id = $2`, userID, discordUserID, hasBlockedDirectMessages))
}

// ListNotificationRecipients returns the links of the given accounts together with whether
// each account is active (accounts without a link are missing from the result).
func (s *Store) ListNotificationRecipients(ctx context.Context, userIDs []int64) ([]NotificationRecipient, error) {
	rows, err := s.db.Query(ctx, `
		SELECT l.user_id, l.discord_user_id, l.dm_channel_id, u.is_active,
		       l.is_guild_member, l.has_blocked_direct_messages
		FROM discord_links l JOIN users u ON u.id = l.user_id
		WHERE l.user_id = ANY($1)`, userIDs)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (NotificationRecipient, error) {
		var recipient NotificationRecipient
		err := row.Scan(&recipient.UserID, &recipient.DiscordUserID, &recipient.DirectMessageChannelID,
			&recipient.IsAccountActive, &recipient.IsGuildMember,
			&recipient.HasBlockedDirectMessages)
		return recipient, err
	})
}

// expectOneRow turns the result of an UPDATE of one link into ErrNotLinked when no row matched.
func expectOneRow(tag pgconn.CommandTag, err error) error {
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotLinked
	}
	return nil
}
