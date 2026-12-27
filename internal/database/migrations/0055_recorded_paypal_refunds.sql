-- Recording a refund that was made directly at PayPal (issue #250).
--
-- Respawn itself always refunds the full share of a person. The orga may refund less at PayPal, e.g. 20 of 25 euros
-- because it keeps a fee. So a refunded share needs the amount that really went back.

-- ---------- Amount ----------

ALTER TABLE event_payment_shares ADD COLUMN refunded_cents INTEGER;

-- Every refund by Respawn was over the full share. For shares without a refund ID (refunded at PayPal before Respawn
-- recorded the capture, migration 0054) this is an assumption: PayPal had the whole payment as refunded, but it may
-- have captured another amount than Respawn asked for. Nobody can tell that apart any more.
UPDATE event_payment_shares SET refunded_cents = amount_cents WHERE status = 'refunded';

-- Set exactly for "refunded", and never more than the person paid. 0 is possible: PayPal took less than the sum of the
-- shares, all of it went back, and nothing was left for this person.
ALTER TABLE event_payment_shares ADD CONSTRAINT event_payment_shares_refunded_cents_check
    CHECK ((status = 'refunded') = (refunded_cents IS NOT NULL)
       AND (refunded_cents IS NULL OR refunded_cents BETWEEN 0 AND amount_cents));

-- ---------- Who recorded it ----------

-- Until now a refunded share without a refund ID had neither a time nor a person. A recorded refund has both, but no
-- ID: one refund at PayPal may be for several people. Whoever is named needs a time; the time alone stays when that
-- account is deleted. Every existing row fulfils this already.
ALTER TABLE event_payment_shares DROP CONSTRAINT event_payment_shares_refunded_check;
ALTER TABLE event_payment_shares ADD CONSTRAINT event_payment_shares_refunded_check
    CHECK (status <> 'refunded' OR paypal_refund_id IS NOT NULL OR refunded_by_user_id IS NULL OR refunded_at IS NOT NULL);
