-- Refunds that were made at PayPal and not by Respawn (issue #233).
--
-- The orga can refund a payment directly at PayPal before Respawn has recorded its capture. Respawn then learns of
-- both at once and stores the payment as refunded, but it only knows the capture: it does not read the refund from
-- PayPal, and nobody refunded the payment in Respawn. Until now a refunded share always needed the ID of the refund.
--
-- Only the rule gets wider, so every existing row stays valid. A refund by Respawn (it has a time) still needs its ID.
ALTER TABLE event_payment_shares DROP CONSTRAINT event_payment_shares_refunded_check;
ALTER TABLE event_payment_shares ADD CONSTRAINT event_payment_shares_refunded_check
    CHECK (status <> 'refunded' OR paypal_refund_id IS NOT NULL OR (refunded_at IS NULL AND refunded_by_user_id IS NULL));
