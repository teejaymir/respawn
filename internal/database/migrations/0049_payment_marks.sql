-- Marks on payments that the orga has to look up at PayPal (audit #220).
--
-- Both are only notes for the list of payments; they change neither the status nor what the payer
-- sees. Existing payments start without a mark: the ticker sets the first one with its next look at a
-- pending payment, and what was captured before cannot be told from the stored rows any more.
ALTER TABLE event_payments
    -- A pending payment whose capture PayPal does not know (404). The payment stays pending, because
    -- giving it up would allow a second one; the ticker looks again every hour and clears the mark once
    -- PayPal knows the capture.
    ADD COLUMN is_capture_unknown    BOOLEAN NOT NULL DEFAULT false,
    -- PayPal captured another amount or currency than the payment asked for. The payment counts as
    -- paid all the same, otherwise the person would pay a second time.
    ADD COLUMN has_unexpected_amount BOOLEAN NOT NULL DEFAULT false;
