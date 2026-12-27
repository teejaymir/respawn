// Database access for the Discord settings (table discord_settings, exactly one row).

package discord

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"respawn/internal/secrets"
)

// Store encapsulates the SQL queries for the Discord settings.
type Store struct {
	db *pgxpool.Pool
}

// NewStore creates a store on the shared connection pool.
func NewStore(db *pgxpool.Pool) *Store {
	return &Store{db: db}
}

// Load reads the settings and decrypts bot token and client secret. A secret that cannot
// be decrypted (the key changed or APP_SECRET_KEY is missing) stays empty and the settings
// come back together with ErrSecretUnreadable: the caller logs it and goes on, so a changed
// key does not stop the whole app from starting.
func (s *Store) Load(ctx context.Context, box *secrets.Box) (Settings, error) {
	// 1. Read the row
	var settings Settings
	var encryptedBotToken, encryptedClientSecret string
	err := s.db.QueryRow(ctx, `
		SELECT is_enabled, application_id, bot_name, bot_token_encrypted, client_secret_encrypted,
		       guild_id, announcement_channel_id, is_nickname_sync_enabled,
		       notifies_tournament_start, notifies_next_match,
		       ticket_channel_id, ticket_mention_role_id, notifies_ticket_created,
		       notifies_ticket_user_reply, notifies_ticket_direct_messages,
		       news_channel_id, news_mention_role_id, notifies_news_published,
		       is_server_card_enabled, invite_channel_id, invite_code, server_card_header
		FROM discord_settings WHERE id = 1`).Scan(&settings.IsEnabled, &settings.ApplicationID,
		&settings.BotName, &encryptedBotToken, &encryptedClientSecret, &settings.GuildID,
		&settings.AnnouncementChannelID, &settings.IsNicknameSyncEnabled,
		&settings.NotifiesTournamentStart, &settings.NotifiesNextMatch,
		&settings.TicketChannelID, &settings.TicketMentionRoleID, &settings.NotifiesTicketCreated,
		&settings.NotifiesTicketUserReply, &settings.NotifiesTicketDirectMessages,
		&settings.NewsChannelID, &settings.NewsMentionRoleID, &settings.NotifiesNewsPublished,
		&settings.IsServerCardEnabled, &settings.InviteChannelID, &settings.InviteCode, &settings.ServerCardHeader)
	if err != nil {
		return Settings{}, err
	}

	// 2. Decrypt both secrets; collect failures instead of stopping at the first
	var decryptErrors []error
	if settings.BotToken, err = box.DecryptOptional(encryptedBotToken); err != nil {
		decryptErrors = append(decryptErrors, err)
	}
	if settings.ClientSecret, err = box.DecryptOptional(encryptedClientSecret); err != nil {
		decryptErrors = append(decryptErrors, err)
	}
	if len(decryptErrors) > 0 {
		return settings, errors.Join(append([]error{ErrSecretUnreadable}, decryptErrors...)...)
	}
	return settings, nil
}

// SaveBot stores a checked bot token (encrypted) together with the application ID and the
// bot's name that Discord reported for it. isNewApplication (the token belongs to another
// application than the stored one) also clears in the same transaction what belonged to the
// old application: its client secret and the server chosen from its server list, with
// everything that depends on the server (see clearGuildDependents). Without a key (nil box):
// secrets.ErrNoKey.
func (s *Store) SaveBot(ctx context.Context, box *secrets.Box, botToken, applicationID, botName string, isNewApplication bool) error {
	encryptedBotToken, err := box.EncryptOptional(botToken)
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `
			UPDATE discord_settings SET bot_token_encrypted = $1, application_id = $2, bot_name = $3,
			       updated_at = now()
			WHERE id = 1`, encryptedBotToken, applicationID, botName); err != nil {
			return err
		}
		if !isNewApplication {
			return nil
		}
		if _, err := tx.Exec(ctx, `
			UPDATE discord_settings SET client_secret_encrypted = '', guild_id = '' WHERE id = 1`); err != nil {
			return err
		}
		return clearGuildDependents(ctx, tx)
	})
}

// SaveGuild stores the chosen server. isNewGuild (another server than the stored one) also
// clears, in the same transaction, what pointed at the old server (see clearGuildDependents):
// those IDs mean nothing on the new one.
func (s *Store) SaveGuild(ctx context.Context, guildID string, isNewGuild bool) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE discord_settings SET guild_id = $1, updated_at = now() WHERE id = 1`, guildID); err != nil {
			return err
		}
		if !isNewGuild {
			return nil
		}
		return clearGuildDependents(ctx, tx)
	})
}

// clearGuildDependents empties everything that holds IDs of the stored server: the announcement, ticket
// and news channels, the roles mentioned in ticket and news posts, the invite channel and invite of the
// server card and the whole role mapping. Without it every full synchronisation would try to hand out
// roles of the old server (404 per member), messages would go to a channel of the wrong server, and
// guests would be invited to it. The members of the old server keep the roles Respawn gave them –
// Respawn no longer manages that server (the page says so).
func clearGuildDependents(ctx context.Context, tx pgx.Tx) error {
	if _, err := tx.Exec(ctx, `
		UPDATE discord_settings SET announcement_channel_id = '', ticket_channel_id = '',
		       ticket_mention_role_id = '', news_channel_id = '', news_mention_role_id = '',
		       invite_channel_id = '', invite_code = '', updated_at = now()
		WHERE id = 1`); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `DELETE FROM discord_role_mappings`)
	return err
}

// SaveClientSecret stores the client secret (encrypted). Without a key (nil box) it cannot
// be saved: secrets.ErrNoKey.
func (s *Store) SaveClientSecret(ctx context.Context, box *secrets.Box, clientSecret string) error {
	encryptedClientSecret, err := box.EncryptOptional(clientSecret)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(ctx, `
		UPDATE discord_settings SET client_secret_encrypted = $1, updated_at = now()
		WHERE id = 1`, encryptedClientSecret)
	return err
}

// SaveOptions stores channels, mentioned role and switches.
func (s *Store) SaveOptions(ctx context.Context, input Options) error {
	_, err := s.db.Exec(ctx, `
		UPDATE discord_settings SET announcement_channel_id = $1, is_nickname_sync_enabled = $2,
		       notifies_tournament_start = $3, notifies_next_match = $4,
		       ticket_channel_id = $5, ticket_mention_role_id = $6, notifies_ticket_created = $7,
		       notifies_ticket_user_reply = $8, notifies_ticket_direct_messages = $9,
		       news_channel_id = $10, news_mention_role_id = $11, notifies_news_published = $12,
		       updated_at = now()
		WHERE id = 1`, input.AnnouncementChannelID, input.IsNicknameSyncEnabled,
		input.NotifiesTournamentStart, input.NotifiesNextMatch,
		input.TicketChannelID, input.TicketMentionRoleID, input.NotifiesTicketCreated,
		input.NotifiesTicketUserReply, input.NotifiesTicketDirectMessages,
		input.NewsChannelID, input.NewsMentionRoleID, input.NotifiesNewsPublished)
	return err
}

// SaveServerCard stores the switch of the server card, what it shows at the top and its invite
// channel. Another channel forgets the remembered invite code in the same statement (the old
// invite belongs to the old channel; the next refresh creates one in the new channel).
func (s *Store) SaveServerCard(ctx context.Context, input ServerCardInput) error {
	_, err := s.db.Exec(ctx, `
		UPDATE discord_settings SET is_server_card_enabled = $1,
		       invite_code = CASE WHEN invite_channel_id = $2 THEN invite_code ELSE '' END,
		       invite_channel_id = $2, server_card_header = $3, updated_at = now()
		WHERE id = 1`, input.IsServerCardEnabled, input.InviteChannelID, input.ServerCardHeader)
	return err
}

// SaveInviteCode remembers the code of the invite the bot created ("" = forget it). It only
// writes while inviteChannelID is still the stored invite channel, so a refresh that ran
// while an administrator chose another channel cannot store an invite of the old one.
// It reports whether a row was changed.
func (s *Store) SaveInviteCode(ctx context.Context, inviteChannelID, inviteCode string) (bool, error) {
	tag, err := s.db.Exec(ctx, `
		UPDATE discord_settings SET invite_code = $2, updated_at = now()
		WHERE id = 1 AND invite_channel_id = $1`, inviteChannelID, inviteCode)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

// SaveActivation switches the connection on or off.
func (s *Store) SaveActivation(ctx context.Context, isEnabled bool) error {
	_, err := s.db.Exec(ctx, `
		UPDATE discord_settings SET is_enabled = $1, updated_at = now()
		WHERE id = 1`, isEnabled)
	return err
}
