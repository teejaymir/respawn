-- Payment shares: one PayPal payment can pay the entry fee of several participants.
--
-- Until now one row of event_payments was one person: the payer was the participant. From here
-- on event_payments is the PayPal payment itself (one order, one capture, the payer, the sum)
-- and the new table event_payment_shares holds one share per participant (their amount, their
-- status, their refund). Every existing payment becomes a payment with exactly one share, so
-- everything that was paid or refunded before stays as it was. This migration only holds the
-- schema and the data transfer; the code that pays for several people comes with later parts
-- of the same feature.
--
-- The migration is final: it already has everything the later parts need (the columns of the
-- notification queue included), because the migrations run on systems with real data and
-- must not be changed afterwards.

-- ---------- Shares ----------

-- One row per participant of a payment. The amount of the payment is the sum of its shares.
CREATE TABLE event_payment_shares (
    id                  BIGINT      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    payment_id          BIGINT      NOT NULL REFERENCES event_payments (id) ON DELETE CASCADE,
    -- a copy of event_payments.event_id: the unique index below needs it, and every question
    -- "what was paid for this registration" asks by event and participant
    event_id            BIGINT      NOT NULL REFERENCES events (id) ON DELETE CASCADE,
    -- the participant the share pays for; NULL after the account was deleted (the record stays)
    user_id             BIGINT      REFERENCES users (id) ON DELETE SET NULL,
    amount_cents        INTEGER     NOT NULL CONSTRAINT event_payment_shares_amount_cents_check
        CHECK (amount_cents BETWEEN 1 AND 100000),
    -- Same values as event_payments.status. The status of a share follows its payment (created,
    -- pending, completed, declined, not_captured, expired); only "refunded" is set per share,
    -- because a refund goes back to the payer person by person. The payment becomes "refunded"
    -- when none of its shares is pending or completed any more.
    status              TEXT        NOT NULL DEFAULT 'created' CONSTRAINT event_payment_shares_status_check
        CHECK (status IN ('created', 'pending', 'completed', 'refunded', 'declined', 'not_captured', 'expired')),
    -- Why Respawn did not capture; per share, because the reason concerns a person (e.g. the
    -- one who withdrew). '' except exactly for not_captured.
    not_captured_reason TEXT        NOT NULL DEFAULT '' CONSTRAINT event_payment_shares_not_captured_reason_check
        CHECK (not_captured_reason IN ('', 'event_full', 'event_ended', 'not_registered', 'already_paid')),
    -- Random base of the PayPal-Request-Id "refund-<key>" of the refund of this share (idempotency:
    -- a repeated request after a lost answer returns the same refund instead of a second one).
    -- Not the row ID, for the same reason as event_payments.request_key.
    refund_request_key  UUID        NOT NULL DEFAULT gen_random_uuid() CONSTRAINT event_payment_shares_refund_request_key_key UNIQUE,
    paypal_refund_id    TEXT        CONSTRAINT event_payment_shares_paypal_refund_id_check
        CHECK (paypal_refund_id ~ '^[A-Z0-9-]{1,50}$'),
    refunded_at         TIMESTAMPTZ,
    refunded_by_user_id BIGINT      REFERENCES users (id) ON DELETE SET NULL,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- a reason exactly for not_captured; a refunded share needs the refund
    CONSTRAINT event_payment_shares_not_captured_check CHECK ((status = 'not_captured') = (not_captured_reason <> '')),
    CONSTRAINT event_payment_shares_refunded_check CHECK (status <> 'refunded' OR paypal_refund_id IS NOT NULL)
);

-- At most one share per registration that holds money (a refunded one may be followed by a new one).
-- This is what keeps a person from being paid for twice, whoever pays.
CREATE UNIQUE INDEX event_payment_shares_one_successful_idx ON event_payment_shares (event_id, user_id)
    WHERE status IN ('pending', 'completed');
-- The shares of one payment (also what the cascade of event_payments uses)
CREATE INDEX event_payment_shares_payment_idx ON event_payment_shares (payment_id);
-- What was paid for one registration, newest first
CREATE INDEX event_payment_shares_attendee_idx ON event_payment_shares (event_id, user_id);

-- ---------- Existing payments become shares ----------

-- Exactly one share per payment, in the order of the payments. The participant is the old user
-- (NULL for a deleted account), the refund moves from the payment to the share. The refund key is
-- the old request_key of the payment: a refund that was started before and never recorded was
-- sent to PayPal as "refund-<request_key>", and the same key lets PayPal answer with that refund
-- instead of making a second one.
INSERT INTO event_payment_shares (payment_id, event_id, user_id, amount_cents, status, not_captured_reason,
                                  refund_request_key, paypal_refund_id, refunded_at, refunded_by_user_id,
                                  created_at, updated_at)
SELECT id, event_id, user_id, amount_cents, status, not_captured_reason,
       request_key, paypal_refund_id, refunded_at, refunded_by_user_id,
       created_at, updated_at
FROM event_payments
ORDER BY id;

-- ---------- The payment itself ----------

-- The unique index of "one successful payment per registration" moved to the shares above. It
-- has to go before the column it uses is renamed.
DROP INDEX event_payments_one_successful_idx;

-- The refund belongs to the share now. Dropping the columns takes the check
-- "refunded needs a refund ID" (event_payments_check2) with them; it is dropped by name first
-- so the migration does not depend on that.
ALTER TABLE event_payments DROP CONSTRAINT event_payments_check2;
ALTER TABLE event_payments DROP COLUMN paypal_refund_id;
ALTER TABLE event_payments DROP COLUMN refunded_at;
ALTER TABLE event_payments DROP COLUMN refunded_by_user_id;

-- The person who pays, who is not necessarily the participant any more (NULL after the account
-- was deleted; the booking record stays)
ALTER TABLE event_payments RENAME COLUMN user_id TO payer_user_id;
ALTER TABLE event_payments RENAME CONSTRAINT event_payments_user_id_fkey TO event_payments_payer_user_id_fkey;

-- The amount is the sum of the shares: at most 10 people with at most 1000 EUR each
ALTER TABLE event_payments DROP CONSTRAINT event_payments_amount_cents_check;
ALTER TABLE event_payments ADD CONSTRAINT event_payments_amount_cents_check CHECK (amount_cents BETWEEN 1 AND 1000000);

-- ---------- Queue of the notification core ----------

-- The messages about payments now point at the payment (the buyer's mail) or at one share (the
-- mail of a participant). A new subject for existing messages is not needed: event_id stays set,
-- so notification_messages_subject_check does not change. Rows of other kinds keep NULL here.
ALTER TABLE notification_messages ADD COLUMN event_payment_id BIGINT REFERENCES event_payments (id) ON DELETE CASCADE;
ALTER TABLE notification_messages ADD COLUMN event_payment_share_id BIGINT REFERENCES event_payment_shares (id) ON DELETE CASCADE;

-- The foreign keys cascade: without an index each deletion of a payment or a share would scan the queue
CREATE INDEX notification_messages_event_payment_idx ON notification_messages (event_payment_id)
    WHERE event_payment_id IS NOT NULL;
CREATE INDEX notification_messages_event_payment_share_idx ON notification_messages (event_payment_share_id)
    WHERE event_payment_share_id IS NOT NULL;

-- Two new kinds: the participant is told that somebody else paid for them, and the payer is told
-- about the refund of a share that was not theirs. The list is the one of 0039 plus these two.
ALTER TABLE notification_messages DROP CONSTRAINT notification_messages_kind_check;
ALTER TABLE notification_messages ADD CONSTRAINT notification_messages_kind_check CHECK (kind IN (
    -- tournaments
    'tournament_started', 'next_match', 'channel_tournament_started',
    'tournament_team_dissolved', 'tournament_member_removed', 'tournament_captain_assigned',
    -- support tickets
    'channel_ticket_created', 'channel_ticket_user_reply',
    'ticket_assigned', 'ticket_user_reply', 'ticket_staff_reply', 'support_team_ticket_created',
    -- events
    'event_registered', 'event_payment_completed', 'event_payment_refunded',
    'event_payment_received', 'event_payment_refunded_to_payer',
    -- seats
    'event_seat_selection_opened', 'event_seat_changed',
    -- circular mails
    'circular_mail',
    -- news
    'news_published', 'channel_news_published'));

-- Messages that are still waiting get their share: the newest share of the recipient whose money
-- PayPal took at some point (pending, completed or refunded) – the same the sender looked up
-- before this migration. A message without a match stays NULL; the sender treats it as outdated.
UPDATE notification_messages message
SET event_payment_share_id = (
        SELECT share.id FROM event_payment_shares share
        WHERE share.event_id = message.event_id AND share.user_id = message.recipient_user_id
          AND share.status IN ('pending', 'completed', 'refunded')
        ORDER BY share.created_at DESC, share.id DESC
        LIMIT 1)
WHERE message.kind IN ('event_payment_completed', 'event_payment_refunded')
  AND message.sent_at IS NULL AND message.dropped_reason = '';

UPDATE notification_messages message
SET event_payment_id = share.payment_id
FROM event_payment_shares share
WHERE share.id = message.event_payment_share_id;
