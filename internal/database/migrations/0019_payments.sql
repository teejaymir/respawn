-- PayPal (package internal/paypal, Admin → PayPal) and payments of entry fees
-- (package internal/payments). The entry fee itself is events.entry_fee_cents (0010_events).
-- Respawn talks to PayPal only outwards (Orders API v2, no webhooks): open payments are
-- checked by a ticker, so the site never has to be reachable from the internet.

-- ---------- Settings ----------

-- Exactly one row (id = 1). The client secret is stored encrypted (internal/secrets,
-- APP_SECRET_KEY) – the database alone must not reveal it; '' = none.
CREATE TABLE paypal_settings (
    id                      SMALLINT    PRIMARY KEY CHECK (id = 1),
    is_enabled              BOOLEAN     NOT NULL DEFAULT false,
    is_sandbox              BOOLEAN     NOT NULL DEFAULT true,  -- true = api-m.sandbox.paypal.com
    client_id               TEXT        NOT NULL DEFAULT '' CHECK (char_length(client_id) <= 200),
    client_secret_encrypted TEXT        NOT NULL DEFAULT '' CHECK (char_length(client_secret_encrypted) <= 2000),
    -- the last failure of a PayPal call (shown under Admin → PayPal); '' = none
    last_error              TEXT        NOT NULL DEFAULT '' CHECK (char_length(last_error) <= 500),
    last_error_at           TIMESTAMPTZ,
    updated_at              TIMESTAMPTZ NOT NULL DEFAULT now()
);
INSERT INTO paypal_settings (id) VALUES (1);

-- ---------- Payments ----------

-- One row per attempt to pay the entry fee of an event. The amount is a snapshot taken when
-- the attempt starts.
CREATE TABLE event_payments (
    id                  BIGINT      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    event_id            BIGINT      NOT NULL REFERENCES events (id) ON DELETE CASCADE,
    -- NULL after the account was deleted; the booking record stays
    user_id             BIGINT      REFERENCES users (id) ON DELETE SET NULL,
    amount_cents        INTEGER     NOT NULL CHECK (amount_cents BETWEEN 1 AND 100000),
    currency            TEXT        NOT NULL DEFAULT 'EUR' CHECK (currency = 'EUR'),
    is_sandbox          BOOLEAN     NOT NULL, -- mode at creation; the ticker expires rows of the other mode
    -- Random base for PayPal-Request-Id (idempotency) and custom_id. Not the row ID: after a
    -- dev reset IDs start at 1 again and PayPal would answer with the result of an old request.
    request_key         UUID        NOT NULL DEFAULT gen_random_uuid() UNIQUE,
    paypal_order_id     TEXT        UNIQUE CHECK (paypal_order_id ~ '^[A-Z0-9-]{1,50}$'), -- NULL until PayPal answered
    paypal_capture_id   TEXT        CHECK (paypal_capture_id ~ '^[A-Z0-9-]{1,50}$'),
    paypal_refund_id    TEXT        CHECK (paypal_refund_id ~ '^[A-Z0-9-]{1,50}$'),
    -- created: waiting for the payer · pending: captured, PayPal still holds the money ·
    -- completed: paid · refunded · declined: PayPal refused · not_captured: Respawn did not
    -- capture (reason below) · expired: never approved, or given up
    status              TEXT        NOT NULL DEFAULT 'created' CHECK (status IN
        ('created', 'pending', 'completed', 'refunded', 'declined', 'not_captured', 'expired')),
    not_captured_reason TEXT        NOT NULL DEFAULT '' CHECK (not_captured_reason IN
        ('', 'event_full', 'event_ended', 'not_registered', 'already_paid')),
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_checked_at     TIMESTAMPTZ, -- last look of the ticker at PayPal
    completed_at        TIMESTAMPTZ,
    refunded_at         TIMESTAMPTZ,
    refunded_by_user_id BIGINT      REFERENCES users (id) ON DELETE SET NULL,
    -- a reason exactly for not_captured; captured states need the capture, refunded the refund
    CHECK ((status = 'not_captured') = (not_captured_reason <> '')),
    CHECK (status NOT IN ('pending', 'completed', 'refunded') OR paypal_capture_id IS NOT NULL),
    CHECK (status <> 'refunded' OR paypal_refund_id IS NOT NULL)
);

-- At most one successful payment per registration (a refunded one may be followed by a new one)
CREATE UNIQUE INDEX event_payments_one_successful_idx ON event_payments (event_id, user_id)
    WHERE status IN ('pending', 'completed');
-- The ticker looks at open rows, the ones it has not looked at for the longest time first
CREATE INDEX event_payments_open_idx ON event_payments (last_checked_at NULLS FIRST)
    WHERE status IN ('created', 'pending');
-- Admin list per event, newest first
CREATE INDEX event_payments_event_idx ON event_payments (event_id, created_at DESC);
